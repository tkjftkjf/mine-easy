package servers_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"reflect"
	"testing"
	"time"

	"github.com/tkjftkjf/mine-easy/internal/servers"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes/fake"
)

func iconPNG(t *testing.T, c color.Color) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 30, 20))
	for y := range 20 {
		for x := range 30 {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	must(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func setIcon(t *testing.T, manager *servers.Manager, id string, data []byte) servers.Server {
	t.Helper()
	server, err := manager.SetIcon(context.Background(), id, data, "image/png")
	must(t, err)
	return server
}

// iconEnv returns the ICON-related env values and the mounted icon key, or false when the pod has no icon.
func iconEnv(t *testing.T, client *fake.Clientset) (map[string]string, []corev1.KeyToPath, bool) {
	t.Helper()
	set := onlySet(t, client)
	env := map[string]string{}
	for _, e := range set.Spec.Template.Spec.Containers[0].Env {
		if e.Name == "ICON" || e.Name == "OVERRIDE_ICON" {
			env[e.Name] = e.Value
		}
	}
	for _, volume := range set.Spec.Template.Spec.Volumes {
		if volume.Name == "icon" {
			return env, volume.ConfigMap.Items, true
		}
	}
	return env, nil, false
}

func TestStoppedServerAppliesIconAndMountsOnlyThatEntry(t *testing.T) {
	ctx, client, manager := backupTestManager(t)
	server := create(t, manager, "alpha")
	got := setIcon(t, manager, server.ID, iconPNG(t, color.NRGBA{R: 255, A: 255}))

	if got.Pending != nil || got.Config.IconHash == "" {
		t.Fatalf("stopped server should apply the icon directly: %+v", got)
	}
	env, items, ok := iconEnv(t, client)
	if !ok {
		t.Fatal("StatefulSet has no icon volume after SetIcon")
	}
	if env["ICON"] != "/config-icon/server-icon.png" || env["OVERRIDE_ICON"] != "TRUE" {
		t.Fatalf("icon env = %v", env)
	}
	want := []corev1.KeyToPath{{Key: "icon-" + got.Config.IconHash, Path: "server-icon.png"}}
	if !reflect.DeepEqual(items, want) {
		t.Fatalf("icon volume items = %+v, want only the icon entry %+v", items, want)
	}
	data, err := manager.Icon(ctx, server.ID)
	must(t, err)
	if !bytes.HasPrefix(data, []byte("\x89PNG")) {
		t.Fatal("Icon did not return a PNG")
	}
}

func TestDeleteIconRemovesPodIconAndPrunesEntry(t *testing.T) {
	ctx, client, manager := backupTestManager(t)
	server := create(t, manager, "alpha")
	setIcon(t, manager, server.ID, iconPNG(t, color.NRGBA{R: 255, A: 255}))
	replaced := setIcon(t, manager, server.ID, iconPNG(t, color.NRGBA{B: 255, A: 255}))

	settings, err := client.CoreV1().ConfigMaps(namespace).Get(ctx, "mine-"+server.ID+"-settings", metav1.GetOptions{})
	must(t, err)
	if len(settings.BinaryData) != 1 || settings.BinaryData["icon-"+replaced.Config.IconHash] == nil {
		t.Fatalf("replacing an icon should prune the old entry, got %d entries", len(settings.BinaryData))
	}

	cleared, err := manager.DeleteIcon(ctx, server.ID)
	must(t, err)
	if cleared.Config.IconHash != "" {
		t.Fatalf("icon hash after delete = %q", cleared.Config.IconHash)
	}
	if env, _, ok := iconEnv(t, client); ok || len(env) != 0 {
		t.Fatalf("pod still has icon settings after delete: env=%v", env)
	}
	if _, err := manager.Icon(ctx, server.ID); !errors.Is(err, servers.ErrNotFound) {
		t.Fatalf("Icon after delete err = %v, want ErrNotFound", err)
	}
}

func TestRunningServerStagesIconUntilRestart(t *testing.T) {
	ctx, client, manager := backupTestManager(t)
	server := create(t, manager, "alpha")
	_, err := manager.Action(ctx, server.ID, "start")
	must(t, err)
	before := onlySet(t, client)

	staged := setIcon(t, manager, server.ID, iconPNG(t, color.NRGBA{G: 255, A: 255}))
	if staged.Config.IconHash != "" || staged.Pending == nil || staged.Pending.IconHash == "" {
		t.Fatalf("running server should stage the icon as pending: %+v", staged)
	}
	if !reflect.DeepEqual(before.Spec.Template, onlySet(t, client).Spec.Template) {
		t.Fatal("staging an icon changed the running pod template")
	}
	pending, err := manager.Icon(ctx, server.ID)
	must(t, err)
	if len(pending) == 0 {
		t.Fatal("Icon should return the pending PNG")
	}

	completeMaintenancePods(client, func(*corev1.Pod) {})
	applied, err := manager.Action(ctx, server.ID, "restart")
	must(t, err)
	if applied.Pending != nil || applied.Config.IconHash != staged.Pending.IconHash {
		t.Fatalf("restart did not apply the pending icon: %+v", applied)
	}
	if _, _, ok := iconEnv(t, client); !ok {
		t.Fatal("restart did not mount the icon")
	}
}

func TestIconChangesAreRejectedDuringMaintenance(t *testing.T) {
	ctx, client, manager := backupTestManager(t)
	server := create(t, manager, "alpha")

	done := make(chan error, 1)
	go func() {
		_, err := manager.Backup(ctx, server.ID)
		done <- err
	}()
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
	_, err := manager.SetIcon(ctx, server.ID, iconPNG(t, color.NRGBA{A: 255}), "image/png")
	if !errors.Is(err, servers.ErrConflict) {
		t.Errorf("SetIcon during maintenance err = %v, want ErrConflict", err)
	}
	worker.Status.Phase = corev1.PodSucceeded
	_, err = pods.UpdateStatus(ctx, worker, metav1.UpdateOptions{})
	must(t, err)
	must(t, <-done)
}

func TestClientCannotChooseIconHash(t *testing.T) {
	ctx, client, manager := backupTestManager(t) // BASE_DOMAIN and EULA are set by the helper
	forged := config("alpha")
	forged.IconHash = "deadbeef"
	created, err := manager.Create(ctx, forged)
	must(t, err)
	if created.Config.IconHash != "" {
		t.Fatalf("Create kept a client-supplied icon hash %q", created.Config.IconHash)
	}
	setIcon(t, manager, created.ID, iconPNG(t, color.NRGBA{A: 255}))
	edit := created.Config
	edit.IconHash = "deadbeef"
	edit.MOTD = "edited"
	updated, err := manager.Update(ctx, created.ID, edit)
	must(t, err)
	if updated.Config.IconHash == "deadbeef" || updated.Config.IconHash == "" {
		t.Fatalf("Update accepted a client-supplied icon hash: %q", updated.Config.IconHash)
	}
	if _, _, ok := iconEnv(t, client); !ok {
		t.Fatal("icon volume disappeared after an unrelated update")
	}
}

func TestRestoreKeepsBackupIconOnlyWhileItsEntryExists(t *testing.T) {
	ctx, client, manager := backupTestManager(t)
	server := create(t, manager, "alpha")
	setIcon(t, manager, server.ID, iconPNG(t, color.NRGBA{R: 255, A: 255}))
	completeMaintenancePods(client, func(*corev1.Pod) {})
	backup, err := manager.Backup(ctx, server.ID)
	must(t, err)
	setIcon(t, manager, server.ID, iconPNG(t, color.NRGBA{B: 255, A: 255}))

	// The applied icon is replaced, so the backup's entry is pruned and cannot be restored.
	must(t, manager.Restore(ctx, server.ID, backup.ID))
	got, err := manager.Get(ctx, server.ID)
	must(t, err)
	if got.Config.IconHash != "" {
		t.Fatalf("restore kept icon %q whose entry was pruned", got.Config.IconHash)
	}
}

func TestRestoreRestoresIconStillStored(t *testing.T) {
	ctx, client, manager := backupTestManager(t)
	server := create(t, manager, "alpha")
	setIcon(t, manager, server.ID, iconPNG(t, color.NRGBA{R: 255, A: 255}))
	completeMaintenancePods(client, func(*corev1.Pod) {})
	backup, err := manager.Backup(ctx, server.ID)
	must(t, err)
	edit := server.Config
	edit.MOTD = "after backup"
	_, err = manager.Update(ctx, server.ID, edit)
	must(t, err)
	must(t, manager.Restore(ctx, server.ID, backup.ID))

	got, err := manager.Get(ctx, server.ID)
	must(t, err)
	if got.Config.IconHash == "" {
		t.Fatal("restore dropped an icon whose entry is still stored")
	}
	if _, err := manager.Icon(ctx, server.ID); err != nil {
		t.Fatalf("restored icon is unavailable: %v", err)
	}
}
