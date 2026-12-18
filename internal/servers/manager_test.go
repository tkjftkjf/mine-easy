package servers_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/tkjftkjf/mine-easy/internal/servers"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
)

const namespace = "minecraft"
const ownerName = "mine-easy-servers"

func anchor(uid types.UID) *corev1.ConfigMap {
	return &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: ownerName, Namespace: namespace, UID: uid}}
}

func config(name string) servers.Config {
	return servers.Config{
		Name: name, Subdomain: name, Type: "VANILLA", Version: "26.4.1",
		Mode: "survival", Difficulty: "normal", MaxPlayers: 10, PVP: true,
		ViewDistance: 10, SimulationDistance: 10, SpawnProtection: 16,
		MOTD: "Minecraft", CPU: "1", Heap: "2G", Storage: "10Gi",
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func create(t *testing.T, manager *servers.Manager, name string) servers.Server {
	t.Helper()
	server, err := manager.Create(context.Background(), config(name))
	must(t, err)
	if server.ID == "" {
		t.Fatal("created server has no ID")
	}
	return server
}

func onlySet(t *testing.T, client *fake.Clientset) appsv1.StatefulSet {
	t.Helper()
	sets, err := client.AppsV1().StatefulSets(namespace).List(context.Background(), metav1.ListOptions{})
	must(t, err)
	if len(sets.Items) != 1 {
		t.Fatalf("got %d StatefulSets, want 1", len(sets.Items))
	}
	return sets.Items[0]
}

func assertOwner(t *testing.T, set appsv1.StatefulSet, uid types.UID) {
	t.Helper()
	for _, owner := range set.OwnerReferences {
		if owner.APIVersion == "v1" && owner.Kind == "ConfigMap" && owner.Name == ownerName && owner.UID == uid {
			return
		}
	}
	t.Fatalf("StatefulSet owners = %+v, want ConfigMap %s with UID %s", set.OwnerReferences, ownerName, uid)
}

func replicas(t *testing.T, set appsv1.StatefulSet) int32 {
	t.Helper()
	if set.Spec.Replicas == nil {
		t.Fatalf("StatefulSet %s has no explicit replica count", set.Name)
	}
	return *set.Spec.Replicas
}

func TestReconcileRecoversWorkloadWithNewOwner(t *testing.T) {
	t.Setenv("BASE_DOMAIN", "mine.gistory.me.kr")
	t.Setenv("EULA", "TRUE")
	ctx := context.Background()
	client := fake.NewSimpleClientset(anchor("old-uid"))
	manager := servers.New(client, namespace)
	server := create(t, manager, "alpha")
	_, err := manager.Action(ctx, server.ID, "start")
	must(t, err)
	set := onlySet(t, client)
	assertOwner(t, set, "old-uid")
	if set.Spec.RevisionHistoryLimit == nil || *set.Spec.RevisionHistoryLimit != 1 {
		t.Errorf("revisionHistoryLimit = %v, want 1", set.Spec.RevisionHistoryLimit)
	}

	maps := client.CoreV1().ConfigMaps(namespace)
	pvcs := client.CoreV1().PersistentVolumeClaims(namespace)
	settings, err := maps.List(ctx, metav1.ListOptions{})
	must(t, err)
	claims, err := pvcs.List(ctx, metav1.ListOptions{})
	must(t, err)
	if len(settings.Items) < 2 || len(claims.Items) == 0 {
		t.Fatalf("want persisted settings and data PVC, got %d ConfigMaps and %d PVCs", len(settings.Items), len(claims.Items))
	}
	for _, item := range settings.Items {
		if item.Name == ownerName {
			continue
		}
		for _, owner := range item.OwnerReferences {
			if owner.UID == "old-uid" || (set.UID != "" && owner.UID == set.UID) {
				t.Fatalf("settings ConfigMap %s depends on workload ownership", item.Name)
			}
		}
	}
	for _, claim := range claims.Items {
		for _, owner := range claim.OwnerReferences {
			if owner.UID == "old-uid" || (set.UID != "" && owner.UID == set.UID) {
				t.Fatalf("PVC %s depends on workload ownership", claim.Name)
			}
		}
	}

	// The fake client has no garbage collector. Simulate removal of the child workload.
	must(t, maps.Delete(ctx, ownerName, metav1.DeleteOptions{}))
	must(t, client.AppsV1().StatefulSets(namespace).Delete(ctx, set.Name, metav1.DeleteOptions{}))
	for _, claim := range claims.Items {
		// A sentinel on each existing claim detects accidental delete-and-create during recovery.
		claim.Annotations = map[string]string{"test.mine-easy/recovery": "preserve"}
		_, err := pvcs.Update(ctx, &claim, metav1.UpdateOptions{})
		must(t, err)
	}
	_, err = maps.Create(ctx, anchor("new-uid"), metav1.CreateOptions{})
	must(t, err)

	restarted := servers.New(client, namespace)
	must(t, restarted.Reconcile(ctx))
	recovered := onlySet(t, client)
	assertOwner(t, recovered, "new-uid")
	if got := replicas(t, recovered); got != 1 {
		t.Fatalf("recovered replicas = %d, want 1", got)
	}
	got, err := restarted.Get(ctx, server.ID)
	must(t, err)
	if !reflect.DeepEqual(got.Config, server.Config) {
		t.Fatalf("recovered config = %+v, want %+v", got.Config, server.Config)
	}
	for _, claim := range claims.Items {
		got, err := pvcs.Get(ctx, claim.Name, metav1.GetOptions{})
		must(t, err)
		if got.Annotations["test.mine-easy/recovery"] != "preserve" {
			t.Errorf("PVC %s was replaced during recovery", claim.Name)
		}
	}
}

func TestStartStopAndDeleteAreIsolated(t *testing.T) {
	t.Setenv("BASE_DOMAIN", "mine.gistory.me.kr")
	t.Setenv("EULA", "TRUE")
	ctx := context.Background()
	client := fake.NewSimpleClientset(anchor("owner-uid"))
	manager := servers.New(client, namespace)
	alpha := create(t, manager, "alpha")
	alphaSet := onlySet(t, client)
	claims := client.CoreV1().PersistentVolumeClaims(namespace)
	alphaClaims, err := claims.List(ctx, metav1.ListOptions{})
	must(t, err)
	if len(alphaClaims.Items) == 0 {
		t.Fatal("creating alpha did not provision any PVCs")
	}
	bravo := create(t, manager, "bravo")
	bothClaims, err := claims.List(ctx, metav1.ListOptions{})
	must(t, err)
	if len(bothClaims.Items) <= len(alphaClaims.Items) {
		t.Fatal("creating bravo did not provision independent PVCs")
	}
	sets := client.AppsV1().StatefulSets(namespace)
	all, err := sets.List(ctx, metav1.ListOptions{})
	must(t, err)
	if len(all.Items) != 2 {
		t.Fatalf("StatefulSets = %d, want 2", len(all.Items))
	}
	bravoSet := all.Items[0]
	if bravoSet.Name == alphaSet.Name {
		bravoSet = all.Items[1]
	}

	assertReplicas := func(name string, want int32) {
		t.Helper()
		set, err := sets.Get(ctx, name, metav1.GetOptions{})
		must(t, err)
		if got := replicas(t, *set); got != want {
			t.Fatalf("replicas for %s = %d, want %d", name, got, want)
		}
	}
	assertReplicas(alphaSet.Name, 0)
	assertReplicas(bravoSet.Name, 0)
	_, err = manager.Action(ctx, alpha.ID, "start")
	must(t, err)
	assertReplicas(alphaSet.Name, 1)
	assertReplicas(bravoSet.Name, 0)
	_, err = manager.Action(ctx, bravo.ID, "start")
	must(t, err)
	_, err = manager.Action(ctx, alpha.ID, "stop")
	must(t, err)
	assertReplicas(alphaSet.Name, 0)
	assertReplicas(bravoSet.Name, 1)

	if err := manager.Delete(ctx, alpha.ID, bravo.Config.Name); err == nil {
		t.Fatal("delete accepted another server's name")
	}
	_, err = manager.Get(ctx, alpha.ID)
	must(t, err)
	assertReplicas(alphaSet.Name, 0)
	for _, claim := range bothClaims.Items {
		_, err := claims.Get(ctx, claim.Name, metav1.GetOptions{})
		must(t, err)
	}
	must(t, manager.Delete(ctx, alpha.ID, alpha.Config.Name))
	for _, claim := range alphaClaims.Items {
		_, err := claims.Get(ctx, claim.Name, metav1.GetOptions{})
		if !apierrors.IsNotFound(err) {
			t.Fatalf("deleted server's PVC %s still present or lookup failed: %v", claim.Name, err)
		}
	}
	remainingClaims, err := claims.List(ctx, metav1.ListOptions{})
	must(t, err)
	if len(remainingClaims.Items) != len(bothClaims.Items)-len(alphaClaims.Items) {
		t.Fatal("deleting alpha changed bravo's PVC count")
	}
	remaining := onlySet(t, client)
	if remaining.Name != bravoSet.Name || replicas(t, remaining) != 1 {
		t.Fatalf("unexpected remaining workload %s", remaining.Name)
	}
	if _, err := manager.Get(ctx, alpha.ID); err == nil {
		t.Fatal("deleted server is still available")
	}
	_, err = manager.Get(ctx, bravo.ID)
	must(t, err)
}

func TestRunningUpdatePersistsPendingWithoutChangingPodTemplate(t *testing.T) {
	t.Setenv("BASE_DOMAIN", "mine.gistory.me.kr")
	t.Setenv("EULA", "TRUE")
	ctx := context.Background()
	client := fake.NewSimpleClientset(anchor("owner-uid"))
	manager := servers.New(client, namespace)
	server := create(t, manager, "alpha")
	_, err := manager.Action(ctx, server.ID, "start")
	must(t, err)
	before := onlySet(t, client)
	before.Status.ReadyReplicas = 1
	_, err = client.AppsV1().StatefulSets(namespace).UpdateStatus(ctx, &before, metav1.UpdateOptions{})
	must(t, err)

	update := server.Config
	update.MOTD = "Edited MOTD"
	got, err := manager.Update(ctx, server.ID, update)
	must(t, err)
	if got.Pending == nil || got.Pending.MOTD != update.MOTD || got.Config.MOTD != server.Config.MOTD {
		t.Fatalf("update changed applied config or failed to stage pending config: %+v", got)
	}
	restarted := servers.New(client, namespace)
	must(t, restarted.Reconcile(ctx))
	persisted, err := restarted.Get(ctx, server.ID)
	must(t, err)
	if persisted.Pending == nil || persisted.Pending.MOTD != update.MOTD {
		t.Fatalf("pending config did not survive reconcile: %+v", persisted)
	}
	after := onlySet(t, client)
	if !reflect.DeepEqual(before.Spec.Template, after.Spec.Template) {
		t.Fatal("staging a pending edit changed the StatefulSet pod template")
	}
}

func TestCreateRejectsInvalidConfig(t *testing.T) {
	t.Setenv("BASE_DOMAIN", "mine.gistory.me.kr")
	t.Setenv("EULA", "TRUE")
	for _, tc := range []struct {
		name string
		edit func(*servers.Config)
	}{
		{"subdomain", func(c *servers.Config) { c.Subdomain = "invalid.example" }},
		{"server type", func(c *servers.Config) { c.Type = "FORGE" }},
		{"max players", func(c *servers.Config) { c.MaxPlayers = -1 }},
		{"CPU", func(c *servers.Config) { c.CPU = "garbage" }},
		{"storage", func(c *servers.Config) { c.Storage = "-1Gi" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			client := fake.NewSimpleClientset(anchor("owner-uid"))
			manager := servers.New(client, namespace)
			cfg := config("alpha")
			tc.edit(&cfg)
			if _, err := manager.Create(ctx, cfg); err == nil {
				t.Fatal("create accepted invalid config")
			}
			list, err := manager.List(ctx)
			must(t, err)
			if len(list) != 0 {
				t.Fatalf("invalid create left servers behind: %+v", list)
			}
		})
	}
}

func TestModsRequireFabricAndStagePendingUntilRestart(t *testing.T) {
	t.Setenv("BASE_DOMAIN", "mine.gistory.me.kr")
	t.Setenv("EULA", "TRUE")
	ctx := context.Background()
	client := fake.NewSimpleClientset(anchor("owner-uid"))
	manager := servers.New(client, namespace)
	mods := []servers.Mod{{ProjectID: "fabric-api", VersionID: "v1"}, {ProjectID: "lithium", VersionID: "v2", Pinned: true}}

	vanilla := config("vanilla")
	vanilla.Mods = mods
	if _, err := manager.Create(ctx, vanilla); err == nil {
		t.Fatal("Create accepted mods on a VANILLA server")
	}

	fabric := config("fabric")
	fabric.Type = "FABRIC"
	fabric.Mods = mods
	server, err := manager.Create(ctx, fabric)
	must(t, err)
	env := map[string]string{}
	for _, e := range onlySet(t, client).Spec.Template.Spec.Containers[0].Env {
		env[e.Name] = e.Value
	}
	if got := env["MODRINTH_PROJECTS"]; got != "fabric-api:v1,lithium:v2" {
		t.Fatalf("MODRINTH_PROJECTS = %q", got)
	}

	_, err = manager.Action(ctx, server.ID, "start")
	must(t, err)
	before := onlySet(t, client)
	before.Status.ReadyReplicas = 1
	_, err = client.AppsV1().StatefulSets(namespace).UpdateStatus(ctx, &before, metav1.UpdateOptions{})
	must(t, err)

	update := server.Config
	update.Mods = mods[:1]
	got, err := manager.Update(ctx, server.ID, update)
	must(t, err)
	if got.Pending == nil || len(got.Pending.Mods) != 1 || len(got.Config.Mods) != 2 {
		t.Fatalf("mod change on running server was not staged as pending: %+v", got)
	}
	if after := onlySet(t, client); !reflect.DeepEqual(before.Spec.Template, after.Spec.Template) {
		t.Fatal("staging a mod change altered the running pod template")
	}
}

func TestDeletingReportsWaitingStepAndRejectsOperations(t *testing.T) {
	t.Setenv("BASE_DOMAIN", "mine.gistory.me.kr")
	t.Setenv("EULA", "TRUE")
	ctx := context.Background()
	client := fake.NewSimpleClientset(anchor("old-uid"))
	manager := servers.New(client, namespace)
	server := create(t, manager, "alpha")
	_, err := manager.Action(ctx, server.ID, "start")
	must(t, err)
	set := onlySet(t, client)
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: set.Name + "-0", Namespace: namespace, Labels: set.Spec.Selector.MatchLabels}}
	_, err = client.CoreV1().Pods(namespace).Create(ctx, pod, metav1.CreateOptions{})
	must(t, err)

	wantError := fmt.Sprintf("waiting for pod %s to stop", pod.Name)
	must(t, manager.Delete(ctx, server.ID, server.Config.Name))
	got, err := manager.Get(ctx, server.ID)
	must(t, err)
	if got.Status != servers.Deleting || got.Error != wantError {
		t.Fatalf("Get during delete = status %q error %q, want %q and %q", got.Status, got.Error, servers.Deleting, wantError)
	}
	listed, err := manager.List(ctx)
	must(t, err)
	if len(listed) != 1 || listed[0].Status != servers.Deleting || listed[0].Error != wantError {
		t.Fatalf("List during delete = %+v, want one Deleting server", listed)
	}

	if _, err := manager.Action(ctx, server.ID, "start"); !errors.Is(err, servers.ErrConflict) {
		t.Errorf("Action during delete = %v, want conflict", err)
	}
	if _, err := manager.Update(ctx, server.ID, config("alpha")); !errors.Is(err, servers.ErrConflict) {
		t.Errorf("Update during delete = %v, want conflict", err)
	}
	if _, err := manager.Backup(ctx, server.ID); !errors.Is(err, servers.ErrConflict) {
		t.Errorf("Backup during delete = %v, want conflict", err)
	}
	must(t, manager.Delete(ctx, server.ID, server.Config.Name))

	must(t, client.CoreV1().Pods(namespace).Delete(ctx, pod.Name, metav1.DeleteOptions{}))
	must(t, manager.Reconcile(ctx))
	listed, err = manager.List(ctx)
	must(t, err)
	if len(listed) != 0 {
		t.Fatalf("List after reconcile = %+v, want no servers", listed)
	}
	if _, err := manager.Get(ctx, server.ID); !errors.Is(err, servers.ErrNotFound) {
		t.Fatalf("Get after reconcile = %v, want not found", err)
	}
}
