package servers

import (
	"context"
	"errors"
	"slices"
	"testing"

	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
)

// fakeRCON records commands and answers "whitelist list" with a fixed reply.
type fakeRCON struct {
	reply     string
	commands  []string
	addrs     []string
	passwords []string
}

func (f *fakeRCON) Execute(_ context.Context, command string) (string, error) {
	f.commands = append(f.commands, command)
	if command == "whitelist list" {
		return f.reply, nil
	}
	return "", nil
}

func (f *fakeRCON) Close() error { return nil }

func (f *fakeRCON) dial(_ context.Context, addr, password string) (rconClient, error) {
	f.addrs = append(f.addrs, addr)
	f.passwords = append(f.passwords, password)
	return f, nil
}

func (f *fakeRCON) reset() { f.commands = nil }

func playersTestManager(t *testing.T) (context.Context, *fake.Clientset, *Manager, *fakeRCON) {
	t.Helper()
	t.Setenv("BASE_DOMAIN", "mine.gistory.me.kr")
	t.Setenv("EULA", "TRUE")
	client := fake.NewSimpleClientset(&core.ConfigMap{ObjectMeta: meta.ObjectMeta{
		Name: anchorName, Namespace: "minecraft", UID: "owner-uid",
	}})
	m := New(client, "minecraft")
	rcon := &fakeRCON{reply: "There are 2 whitelisted players: alice, Carol"}
	m.dialRCON = rcon.dial
	return context.Background(), client, m, rcon
}

// startRunning creates a server, starts it and marks its pod Ready with the given UID.
func startRunning(t *testing.T, ctx context.Context, client *fake.Clientset, m *Manager, podUID types.UID) string {
	t.Helper()
	server, err := m.Create(ctx, Config{Name: "lobby", Subdomain: "lobby", Type: "VANILLA", Version: "26.4.1",
		Mode: "survival", Difficulty: "normal", CPU: "1", Heap: "2G", Storage: "10Gi"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Action(ctx, server.ID, "start"); err != nil {
		t.Fatal(err)
	}
	name := resourceName(server.ID)
	set, err := client.AppsV1().StatefulSets("minecraft").Get(ctx, name, meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	set.Status = apps.StatefulSetStatus{ReadyReplicas: 1, CurrentRevision: "rev", UpdateRevision: "rev"}
	if _, err := client.AppsV1().StatefulSets("minecraft").Update(ctx, set, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	pod := &core.Pod{
		ObjectMeta: meta.ObjectMeta{Name: name + "-0", Namespace: "minecraft", UID: podUID, Labels: ownership(server.ID),
			OwnerReferences: []meta.OwnerReference{{APIVersion: "apps/v1", Kind: "StatefulSet", Name: name, UID: set.UID, Controller: ptr(true)}}},
		Status: core.PodStatus{PodIP: "10.0.0.7"},
	}
	if _, err := client.CoreV1().Pods("minecraft").Create(ctx, pod, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	return server.ID
}

func ptr[T any](v T) *T { return &v }

func TestRunningServerSyncsPlayersOverRCONOnce(t *testing.T) {
	ctx, client, m, rcon := playersTestManager(t)
	id := startRunning(t, ctx, client, m, "pod-1")

	status, err := m.SetPlayers(ctx, id, Players{WhitelistEnabled: true,
		Whitelist: []string{"Alice", "bob_1"}, Ops: []string{"Dave"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"whitelist on", "whitelist list", "whitelist add bob_1", "whitelist remove Carol", "op Dave"}
	if !slices.Equal(rcon.commands, want) {
		t.Fatalf("commands = %q, want %q", rcon.commands, want)
	}
	if !status.Applied || status.Error != "" {
		t.Fatalf("status = %+v, want applied without error", status)
	}
	if rcon.addrs[0] != "10.0.0.7:25575" {
		t.Fatalf("dialed %q, want the pod IP on the RCON port", rcon.addrs[0])
	}
	secret, err := client.CoreV1().Secrets("minecraft").Get(ctx, rconSecretName(id), meta.GetOptions{})
	if err != nil || rcon.passwords[0] != string(secret.Data["password"]) || rcon.passwords[0] == "" {
		t.Fatalf("RCON password does not come from the server secret: %v", err)
	}

	// An unchanged state on the same pod sends nothing, so reconcile is cheap.
	rcon.reset()
	cm, s, err := m.load(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.reconcilePlayers(ctx, cm, id, &s); err != nil {
		t.Fatal(err)
	}
	if len(rcon.commands) != 0 {
		t.Fatalf("unchanged state sent %q", rcon.commands)
	}

	// An error from an earlier attempt is stale once the same state is applied to this pod.
	cm, s, err = m.load(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	s.PlayersError = "connect RCON: connection refused"
	if err := m.reconcilePlayers(ctx, cm, id, &s); err != nil {
		t.Fatal(err)
	}
	if status, err := m.Players(ctx, id); err != nil || status.Error != "" || !status.Applied {
		t.Fatalf("stale error kept: %+v, %v", status, err)
	}

	// Removing an op deops only names this manager granted, and the diff uses the stored list.
	rcon.reset()
	status, err = m.SetPlayers(ctx, id, Players{Whitelist: []string{"alice"}})
	if err != nil {
		t.Fatal(err)
	}
	want = []string{"whitelist off", "whitelist list", "whitelist remove Carol", "deop Dave"}
	if !slices.Equal(rcon.commands, want) {
		t.Fatalf("commands = %q, want %q", rcon.commands, want)
	}
	if !status.Applied {
		t.Fatalf("status = %+v, want applied", status)
	}
}

func TestStoppedServerKeepsPlayersAndAppliesAtStart(t *testing.T) {
	ctx, client, m, rcon := playersTestManager(t)
	id := startRunning(t, ctx, client, m, "pod-1")
	if _, err := m.Action(ctx, id, "stop"); err != nil {
		t.Fatal(err)
	}
	status, err := m.SetPlayers(ctx, id, Players{Whitelist: []string{"alice_1"}})
	if err != nil {
		t.Fatal(err)
	}
	if status.Applied || len(rcon.commands) != 0 || len(rcon.addrs) != 0 {
		t.Fatalf("stopped server: status %+v, commands %q", status, rcon.commands)
	}

	// A later start gets a new pod; reconcile then pushes the saved state once.
	if _, err := m.Action(ctx, id, "start"); err != nil {
		t.Fatal(err)
	}
	set, err := client.AppsV1().StatefulSets("minecraft").Get(ctx, resourceName(id), meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	set.Status = apps.StatefulSetStatus{ReadyReplicas: 1, CurrentRevision: "rev", UpdateRevision: "rev"}
	if _, err := client.AppsV1().StatefulSets("minecraft").Update(ctx, set, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	// The fake clientset keeps the old pod after stop; a real kubelet removes it.
	if err := client.CoreV1().Pods("minecraft").Delete(ctx, resourceName(id)+"-0", meta.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	pod := &core.Pod{
		ObjectMeta: meta.ObjectMeta{Name: resourceName(id) + "-0", Namespace: "minecraft", UID: "pod-2", Labels: ownership(id),
			OwnerReferences: []meta.OwnerReference{{APIVersion: "apps/v1", Kind: "StatefulSet", Name: set.Name, UID: set.UID, Controller: ptr(true)}}},
		Status: core.PodStatus{PodIP: "10.0.0.8"},
	}
	if _, err := client.CoreV1().Pods("minecraft").Create(ctx, pod, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	cm, s, err := m.load(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	rcon.reset()
	if err := m.reconcilePlayers(ctx, cm, id, &s); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(rcon.commands, "whitelist add alice_1") || rcon.addrs[len(rcon.addrs)-1] != "10.0.0.8:25575" {
		t.Fatalf("start did not apply saved players: commands %q addrs %q", rcon.commands, rcon.addrs)
	}
	status, err = m.Players(ctx, id)
	if err != nil || !status.Applied {
		t.Fatalf("Players = %+v, %v; want applied", status, err)
	}
}

func TestPlayersRejectsInvalidNamesAndDeduplicates(t *testing.T) {
	ctx, client, m, _ := playersTestManager(t)
	id := startRunning(t, ctx, client, m, "pod-1")

	invalid := []Players{
		{Whitelist: []string{"ab"}},
		{Whitelist: []string{"seventeen_chars_x"}},
		{Ops: []string{"bad-name"}},
		{Whitelist: []string{"has space"}},
		{Ops: make([]string, maxPlayerEntries+1)},
	}
	for _, p := range invalid {
		if _, err := m.SetPlayers(ctx, id, p); !errors.Is(err, ErrInvalid) {
			t.Errorf("SetPlayers(%+v) error = %v, want ErrInvalid", p, err)
		}
	}

	status, err := m.SetPlayers(ctx, id, Players{Whitelist: []string{"Steve_1", "steve_1", "Alex_22"}, Ops: []string{"Alex_22", "ALEX_22"}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(status.Whitelist, []string{"Steve_1", "Alex_22"}) || !slices.Equal(status.Ops, []string{"Alex_22"}) {
		t.Fatalf("normalized players = %+v", status.Players)
	}
}

func TestPlayersRejectedWhileMaintenance(t *testing.T) {
	ctx, client, m, _ := playersTestManager(t)
	id := startRunning(t, ctx, client, m, "pod-1")
	cm, s, err := m.load(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	s.Operation = &backupOperation{Kind: "backup"}
	if err := m.save(ctx, cm, s); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetPlayers(ctx, id, Players{}); !errors.Is(err, ErrConflict) {
		t.Fatalf("SetPlayers during maintenance error = %v, want ErrConflict", err)
	}
}

func TestDeleteRemovesRCONSecret(t *testing.T) {
	ctx, client, m, _ := playersTestManager(t)
	id := startRunning(t, ctx, client, m, "pod-1")
	if _, err := client.CoreV1().Secrets("minecraft").Get(ctx, rconSecretName(id), meta.GetOptions{}); err != nil {
		t.Fatalf("RCON secret missing before delete: %v", err)
	}
	if _, err := m.Action(ctx, id, "stop"); err != nil {
		t.Fatal(err)
	}
	// Delete waits for the pod to stop; the fake clientset has no kubelet to remove it.
	if err := client.CoreV1().Pods("minecraft").Delete(ctx, resourceName(id)+"-0", meta.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := m.Delete(ctx, id, "lobby"); err != nil {
		t.Fatal(err)
	}
	_, err := client.CoreV1().Secrets("minecraft").Get(ctx, rconSecretName(id), meta.GetOptions{})
	if !apierrors.IsNotFound(err) {
		t.Fatalf("RCON secret after delete: %v, want NotFound", err)
	}
}

func TestWorkloadReadsRCONPasswordFromSecret(t *testing.T) {
	ctx, client, m, _ := playersTestManager(t)
	id := startRunning(t, ctx, client, m, "pod-1")
	set, err := client.AppsV1().StatefulSets("minecraft").Get(ctx, resourceName(id), meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, env := range set.Spec.Template.Spec.Containers[0].Env {
		if env.Name == "RCON_PASSWORD" {
			ref := env.ValueFrom.SecretKeyRef
			if ref == nil || ref.Name != rconSecretName(id) || ref.Key != "password" || env.Value != "" {
				t.Fatalf("RCON_PASSWORD = %+v, want secretKeyRef to %s", env, rconSecretName(id))
			}
			return
		}
	}
	t.Fatal("workload has no RCON_PASSWORD")
}
