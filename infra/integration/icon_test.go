package integration_test

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/tkjftkjf/mine-easy/internal/servers"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Run with MINE_EASY_K3D=1 against the dedicated local cluster. It starts one real
// Vanilla server with an icon and checks the file that itzg copies into /data.
func TestK3dServerIcon(t *testing.T) {
	if os.Getenv("MINE_EASY_K3D") != "1" {
		t.Skip("set MINE_EASY_K3D=1 to run against the dedicated k3d cluster")
	}
	kube := localK3dClient(t)
	kubeconfig := k3dKubeconfigPath(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	namespaces := kube.CoreV1().Namespaces()
	ns, err := namespaces.Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{GenerateName: "mine-easy-icon-"},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("create integration namespace: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		err := namespaces.Delete(ctx, ns.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &ns.UID}})
		if err != nil && !apierrors.IsNotFound(err) {
			t.Errorf("delete integration namespace %s: %v", ns.Name, err)
		}
	})
	if _, err := kube.CoreV1().ConfigMaps(ns.Name).Create(ctx, &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "mine-easy-servers"},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatalf("create workload owner ConfigMap: %v", err)
	}

	t.Setenv("BASE_DOMAIN", ns.Name+".test")
	t.Setenv("EULA", "TRUE")
	t.Setenv("MINECRAFT_IMAGE", "itzg/minecraft-server:java25")
	t.Setenv("STORAGE_CLASS", "local-path")
	t.Setenv("BACKUP_STORAGE", "1Gi")
	manager := servers.New(kube, ns.Name)

	created, err := manager.Create(ctx, servers.Config{
		Name: "Icon Vanilla", Subdomain: "icon", Type: "VANILLA", Version: "26.4.1",
		Mode: "survival", Difficulty: "normal", MaxPlayers: 2, PVP: true,
		ViewDistance: 3, SimulationDistance: 3, SpawnProtection: 16,
		CPU: "1", Heap: "1G", Storage: "1Gi",
	})
	if err != nil {
		t.Fatalf("create server: %v", err)
	}
	// A non-square input exercises the crop and scale path before itzg sees the file.
	img := image.NewNRGBA(image.Rect(0, 0, 120, 40))
	for y := range 40 {
		for x := range 120 {
			img.Set(x, y, color.NRGBA{R: uint8(x * 2), G: uint8(y * 6), B: 128, A: 255})
		}
	}
	var source bytes.Buffer
	if err := png.Encode(&source, img); err != nil {
		t.Fatal(err)
	}
	withIcon, err := manager.SetIcon(ctx, created.ID, source.Bytes(), "image/png")
	if err != nil {
		t.Fatalf("set icon: %v", err)
	}
	if withIcon.Config.IconHash == "" {
		t.Fatal("stopped server did not apply the icon")
	}

	if _, err := manager.Action(ctx, created.ID, "start"); err != nil {
		t.Fatalf("start server: %v", err)
	}
	pod := "mine-" + created.ID + "-0"
	poll(t, ctx, pod+" Running", 8*time.Minute, func(ctx context.Context) (bool, error) {
		current, err := manager.Get(ctx, created.ID)
		if err != nil {
			return false, err
		}
		if current.Status == servers.Failed {
			t.Fatalf("server entered Failed: %s", current.Error)
		}
		return current.Status == servers.Running, nil
	})

	// kubectl gets the dedicated kubeconfig and context explicitly.
	kubectl := func(args ...string) (string, error) {
		full := append([]string{"--kubeconfig", kubeconfig, "--context", k3dContext, "--namespace", ns.Name}, args...)
		out, err := exec.CommandContext(ctx, "kubectl", full...).CombinedOutput()
		return string(out), err
	}
	// PNG header: 8-byte signature, then IHDR width and height as big-endian uint32.
	header, err := kubectl("exec", pod, "--container", "minecraft", "--",
		"sh", "-c", "od -An -tu1 -N24 /data/server-icon.png")
	if err != nil {
		t.Fatalf("read /data/server-icon.png from %s: %v\n%s", pod, err, header)
	}
	if got := strings.Fields(header); len(got) != 24 || got[0] != "137" || got[1] != "80" ||
		strings.Join(got[16:24], " ") != "0 0 0 64 0 0 0 64" {
		t.Fatalf("/data/server-icon.png is not a 64x64 PNG: %q", header)
	}

	logs, err := kube.CoreV1().Pods(ns.Name).GetLogs(pod, &corev1.PodLogOptions{
		Container: "minecraft", TailLines: int64Ptr(2000),
	}).DoRaw(ctx)
	if err != nil {
		t.Fatalf("read logs from %s: %v", pod, err)
	}
	for _, line := range strings.Split(string(logs), "\n") {
		lower := strings.ToLower(line)
		if strings.Contains(lower, "icon") && (strings.Contains(lower, "error") || strings.Contains(lower, "fail") || strings.Contains(lower, "exception")) {
			t.Fatalf("icon error in server log: %s", line)
		}
	}
	t.Logf("pod %s has /data/server-icon.png as a 64x64 PNG; server log has no icon error", pod)
}

func int64Ptr(v int64) *int64 { return &v }
