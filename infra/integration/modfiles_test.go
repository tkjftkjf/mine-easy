package integration_test

import (
	"context"
	"encoding/json"
	"github.com/tkjftkjf/mine-easy/internal/servers"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"os"
	"testing"
	"time"
)

// Exercise the real PVC reader and backup worker without starting Minecraft.
func TestK3dModFiles(t *testing.T) {
	if os.Getenv("MINE_EASY_TEST_FILES") != "1" {
		t.Skip("local k3d only")
	}
	kube := localK3dClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	namespaces := kube.CoreV1().Namespaces()
	ns, err := namespaces.Create(ctx, &core.Namespace{ObjectMeta: meta.ObjectMeta{GenerateName: "mine-easy-files-"}}, meta.CreateOptions{})
	must(err)
	defer func() {
		must(namespaces.Delete(context.Background(), ns.Name, meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &ns.UID}}))
	}()
	maps := kube.CoreV1().ConfigMaps(ns.Name)
	_, err = maps.Create(ctx, &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: "mine-easy-servers"}}, meta.CreateOptions{})
	must(err)
	t.Setenv("BASE_DOMAIN", "example.test")
	t.Setenv("EULA", "TRUE")
	t.Setenv("MINECRAFT_IMAGE", "busybox:1.37.0")
	t.Setenv("BACKUP_STORAGE", "64Mi")
	m := servers.New(kube, ns.Name)
	s, err := m.Create(ctx, servers.Config{Name: "fixture", Subdomain: "fixture", Type: "FABRIC", Version: "26.4.1", Mode: "survival", Difficulty: "normal", MaxPlayers: 10, Storage: "1Gi", CPU: "1", Heap: "1G", ViewDistance: 8, SimulationDistance: 6})
	must(err)
	name := "mine-" + s.ID
	cm, err := maps.Get(ctx, name+"-settings", meta.GetOptions{})
	must(err)
	var settings map[string]any
	must(json.Unmarshal([]byte(cm.Data["settings.json"]), &settings))
	settings["started"] = true
	data, err := json.Marshal(settings)
	must(err)
	cm.Data["settings.json"] = string(data)
	_, err = maps.Update(ctx, cm, meta.UpdateOptions{})
	must(err)
	pods := kube.CoreV1().Pods(ns.Name)
	seed := func(script string) {
		p, err := pods.Create(ctx, &core.Pod{ObjectMeta: meta.ObjectMeta{GenerateName: "fixture-"}, Spec: core.PodSpec{RestartPolicy: core.RestartPolicyNever, Containers: []core.Container{{Name: "seed", Image: "busybox:1.37.0", Command: []string{"sh", "-ec", script}, VolumeMounts: []core.VolumeMount{{Name: "data", MountPath: "/data"}}}}, Volumes: []core.Volume{{Name: "data", VolumeSource: core.VolumeSource{PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: name + "-world"}}}}}}, meta.CreateOptions{})
		must(err)
		poll(t, ctx, "seed", time.Minute, func(ctx context.Context) (bool, error) {
			got, err := pods.Get(ctx, p.Name, meta.GetOptions{})
			if err != nil {
				return false, err
			}
			return got.Status.Phase == core.PodSucceeded, nil
		})
		must(pods.Delete(ctx, p.Name, meta.DeleteOptions{}))
	}
	seed("mkdir -p /data/config/servercore; echo 'a=1' >/data/config/lithium.properties; echo 'enabled: false' >/data/config/servercore/config.yml; ln -s /etc/passwd /data/config/bad.yml")
	req := authenticatedAPI(t, ctx, m)
	base := "/api/servers/" + s.ID
	files := base + "/mod-files"
	req(ctx, "GET", files+"?path=../server.properties", nil, 400, nil)
	var paths []string
	req(ctx, "GET", files, nil, 200, &paths)
	if len(paths) != 2 || paths[1] != "servercore/config.yml" {
		t.Fatal(paths)
	}
	var f servers.ModFile
	read := func() { req(ctx, "GET", files+"?path=servercore/config.yml", nil, 200, &f) }
	read()
	if f.Content != "enabled: false\n" {
		t.Fatal(f)
	}
	f.Content = "enabled: true\n"
	req(ctx, "PUT", files, f, 200, &s)
	if len(s.PendingFiles) != 1 || s.PendingFiles[0] != f.Path || s.Pending == nil {
		t.Fatal(s)
	}
	req(ctx, "PUT", files, f, 409, nil)
	req(ctx, "POST", base+"/cancel", nil, 200, &s)
	read()
	if f.Content != "enabled: false\n" {
		t.Fatal(f)
	}
	f.Content = "enabled: true\n"
	req(ctx, "PUT", files, f, 200, &s)
	var second servers.ModFile
	readSecond := func() { req(ctx, "GET", files+"?path=lithium.properties", nil, 200, &second) }
	readSecond()
	second.Content = "a=2\n"
	req(ctx, "PUT", files, second, 200, &s)
	if len(s.PendingFiles) != 2 {
		t.Fatal(s.PendingFiles)
	}
	readSecond()
	second.Content = "a=3\n"
	req(ctx, "PUT", files, second, 200, &s)
	seed("grep -qx 'a=1' /data/config/lithium.properties && grep -qx 'enabled: false' /data/config/servercore/config.yml")
	s = servers.Server{} // Decode omitted optional fields into a fresh response.
	req(ctx, "POST", base+"/start", nil, 200, &s)
	if s.Pending != nil || len(s.PendingFiles) != 0 {
		t.Fatal(s)
	}
	req(ctx, "POST", base+"/stop", nil, 200, &s)
	read()
	if f.Content != "enabled: true\n" {
		t.Fatal(f)
	}
	readSecond()
	if second.Content != "a=3\n" {
		t.Fatal(second)
	}
	backups, err := m.Backups(ctx, s.ID)
	must(err)
	if len(backups) != 1 || !backups[0].Automatic {
		t.Fatal(backups)
	}
	must(m.Restore(ctx, s.ID, backups[0].ID))
	readSecond()
	if second.Content != "a=1\n" {
		t.Fatal(second)
	}
	second.Content = "a=4\n"
	req(ctx, "PUT", files, second, 200, nil)
	read()
	if f.Content != "enabled: false\n" {
		t.Fatal("backup did not retain original")
	}
	f.Content = "enabled: true\n"
	req(ctx, "PUT", files, f, 200, nil)
	seed("echo 'enabled: false # external change' >/data/config/servercore/config.yml")
	if _, err := m.Action(ctx, s.ID, "start"); err == nil {
		t.Fatal("overwrote concurrent edit")
	}
	req(ctx, "POST", base+"/cancel", nil, 200, nil)
	read()
	readSecond()
	if second.Content != "a=1\n" {
		t.Fatal("partial application")
	}
	if f.Content != "enabled: false # external change\n" {
		t.Fatal("external change was lost")
	}
}
