package servers_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/tkjftkjf/mine-easy/internal/servers"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func backupTestManager(t *testing.T) (context.Context, *fake.Clientset, *servers.Manager) {
	t.Helper()
	t.Setenv("BASE_DOMAIN", "mine.gistory.me.kr")
	t.Setenv("EULA", "TRUE")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	client := fake.NewSimpleClientset(anchor("owner-uid"))
	return ctx, client, servers.New(client, namespace)
}

func completeMaintenancePods(client *fake.Clientset, check func(*corev1.Pod)) {
	client.PrependReactor("create", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		pod := action.(k8stesting.CreateAction).GetObject().(*corev1.Pod)
		check(pod)
		// The fake API has no kubelet. Persist a terminal status for the manager to observe.
		completed := pod.DeepCopy()
		if completed.Name == "" {
			completed.Name = completed.GenerateName + "test"
		}
		completed.Status.Phase = corev1.PodSucceeded
		err := client.Tracker().Create(action.GetResource(), completed, action.GetNamespace())
		return true, completed, err
	})
}

func TestBackupRejectsUnknownID(t *testing.T) {
	ctx, client, manager := backupTestManager(t)
	server := create(t, manager, "alpha")
	client.ClearActions()

	if err := manager.Restore(ctx, server.ID, "aaaaaaaaaaaaaaaaaaaaaaaaaa"); err == nil {
		t.Error("Restore accepted an unknown backup ID")
	}
	if err := manager.DeleteBackup(ctx, server.ID, "aaaaaaaaaaaaaaaaaaaaaaaaaa"); err == nil {
		t.Error("DeleteBackup accepted an unknown backup ID")
	}
	for _, action := range client.Actions() {
		if action.Matches("create", "pods") {
			t.Error("unknown backup ID started a maintenance pod")
		}
	}
}

func TestBackupOwnershipIsIsolated(t *testing.T) {
	ctx, client, manager := backupTestManager(t)
	alpha := create(t, manager, "alpha")
	claims, err := client.CoreV1().PersistentVolumeClaims(namespace).List(ctx, metav1.ListOptions{})
	must(t, err)
	wantClaims := make(map[string]bool)
	for _, claim := range claims.Items {
		wantClaims[claim.Name] = true
	}
	if len(wantClaims) != 2 {
		t.Fatalf("alpha has %d PVCs, want world and backup PVCs", len(wantClaims))
	}
	bravo := create(t, manager, "bravo")

	var maintenancePods int
	completeMaintenancePods(client, func(pod *corev1.Pod) {
		maintenancePods++
		claimsByVolume := make(map[string]string)
		for _, volume := range pod.Spec.Volumes {
			if volume.PersistentVolumeClaim != nil {
				claimsByVolume[volume.Name] = volume.PersistentVolumeClaim.ClaimName
			}
		}
		gotClaims := make(map[string]bool)
		for _, container := range pod.Spec.Containers {
			for _, mount := range container.VolumeMounts {
				if claim := claimsByVolume[mount.Name]; claim != "" {
					gotClaims[claim] = true
				}
			}
		}
		if !reflect.DeepEqual(gotClaims, wantClaims) {
			t.Errorf("maintenance pod PVCs = %v, want alpha PVCs %v", gotClaims, wantClaims)
		}
	})
	backup, err := manager.Backup(ctx, alpha.ID)
	must(t, err)
	if backup.ID == "" || maintenancePods != 1 {
		t.Fatalf("backup ID = %q, maintenance pods = %d, want an ID and one pod", backup.ID, maintenancePods)
	}

	otherBackups, err := manager.Backups(ctx, bravo.ID)
	must(t, err)
	if len(otherBackups) != 0 {
		t.Errorf("bravo can see alpha's backup: %+v", otherBackups)
	}
	if err := manager.Restore(ctx, bravo.ID, backup.ID); err == nil {
		t.Error("bravo restored alpha's backup")
	}
	if err := manager.DeleteBackup(ctx, bravo.ID, backup.ID); err == nil {
		t.Error("bravo deleted alpha's backup")
	}
	if maintenancePods != 1 {
		t.Errorf("cross-server operations started %d additional maintenance pods", maintenancePods-1)
	}

	ownedBackups, err := manager.Backups(ctx, alpha.ID)
	must(t, err)
	if len(ownedBackups) != 1 || ownedBackups[0].ID != backup.ID {
		t.Fatalf("alpha backups = %+v, want original backup %q", ownedBackups, backup.ID)
	}
}

func TestRestartRetainsPendingSettingsWhenBackupCreationFails(t *testing.T) {
	ctx, client, manager := backupTestManager(t)
	server := create(t, manager, "alpha")
	_, err := manager.Action(ctx, server.ID, "start")
	must(t, err)
	pending := server.Config
	pending.MOTD = "Pending MOTD"
	_, err = manager.Update(ctx, server.ID, pending)
	must(t, err)
	before := onlySet(t, client)

	var attempted bool
	client.PrependReactor("create", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
		attempted = true
		return true, nil, errors.New("forced backup pod creation failure")
	})
	if _, err := manager.Action(ctx, server.ID, "restart"); err == nil {
		t.Error("restart succeeded despite backup pod creation failure")
	}
	if !attempted {
		t.Error("restart did not attempt to create a backup pod")
	}

	reloaded := servers.New(client, namespace)
	got, err := reloaded.Get(ctx, server.ID)
	must(t, err)
	if !reflect.DeepEqual(got.Config, server.Config) || got.Pending == nil || !reflect.DeepEqual(*got.Pending, pending) {
		t.Fatalf("settings after failed restart = %+v, want original config and pending edit", got)
	}
	after := onlySet(t, client)
	if !reflect.DeepEqual(before.Spec.Template, after.Spec.Template) {
		t.Error("failed restart changed the StatefulSet pod template")
	}
}

func TestRestoreRetainsCurrentServerAndResourceSettings(t *testing.T) {
	ctx, client, manager := backupTestManager(t)
	server := create(t, manager, "alpha")
	completeMaintenancePods(client, func(*corev1.Pod) {})
	backup, err := manager.Backup(ctx, server.ID)
	must(t, err)

	current := server.Config
	current.Name = "alpha-renamed"
	current.Subdomain = "alpha-renamed"
	current.CPU = "2"
	current.Heap = "3G"
	current.Storage = "12Gi"
	current.MOTD = "MOTD after backup"
	_, err = manager.Update(ctx, server.ID, current)
	must(t, err)
	must(t, manager.Restore(ctx, server.ID, backup.ID))

	reloaded := servers.New(client, namespace)
	got, err := reloaded.Get(ctx, server.ID)
	must(t, err)
	want := current
	want.MOTD = server.Config.MOTD
	if !reflect.DeepEqual(got.Config, want) || got.Pending != nil {
		t.Fatalf("settings after restore = %+v, want %+v with no pending edit", got, want)
	}
}

func TestStatusReportsMaintenanceDuringBackup(t *testing.T) {
	ctx, client, manager := backupTestManager(t)
	server := create(t, manager, "alpha")
	done := make(chan error, 1)
	go func() {
		_, err := manager.Backup(ctx, server.ID)
		done <- err
	}()

	// The fake API has no kubelet, so the worker Pod stays Pending until the test finishes it.
	pods := client.CoreV1().Pods(namespace)
	var worker *corev1.Pod
	must(t, wait.PollUntilContextTimeout(ctx, 10*time.Millisecond, 5*time.Second, true, func(ctx context.Context) (bool, error) {
		list, err := pods.List(ctx, metav1.ListOptions{})
		if err != nil || len(list.Items) == 0 {
			return false, err
		}
		worker = &list.Items[0]
		return true, nil
	}))
	during, err := manager.Get(ctx, server.ID)
	must(t, err)
	worker.Status.Phase = corev1.PodSucceeded
	_, err = pods.UpdateStatus(ctx, worker, metav1.UpdateOptions{})
	must(t, err)
	must(t, <-done)

	if during.Status != servers.Maintenance || during.Operation != "backup" {
		t.Errorf("status during backup = %q operation %q, want Maintenance and backup", during.Status, during.Operation)
	}
	after, err := manager.Get(ctx, server.ID)
	must(t, err)
	if after.Status == servers.Maintenance || after.Operation != "" {
		t.Errorf("status after backup = %q operation %q, want maintenance cleared", after.Status, after.Operation)
	}
}
