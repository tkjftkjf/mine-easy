package integration_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/tkjftkjf/mine-easy/internal/httpapi"
	"github.com/tkjftkjf/mine-easy/internal/rcon"
	"github.com/tkjftkjf/mine-easy/internal/servers"
	"golang.org/x/crypto/bcrypt"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
	appsclient "k8s.io/client-go/kubernetes/typed/apps/v1"
	"k8s.io/client-go/tools/clientcmd"
)

const (
	k3dContext      = "k3d-mine-easy"
	k3dServer       = "https://127.0.0.1:16443"
	routeAnnotation = "mc-router.itzg.me/externalServerName"
	markerFile      = "/data/world/mine-easy-marker"
)

// Run with MINE_EASY_K3D=1 against the dedicated local cluster (docs/local-k3s.md).
// The test accepts the Minecraft EULA for that cluster only and starts real
// Vanilla servers. Use -timeout 30m or more with go test.
func TestK3dServerLifecycle(t *testing.T) {
	if os.Getenv("MINE_EASY_K3D") != "1" {
		t.Skip("set MINE_EASY_K3D=1 to run against the dedicated k3d cluster")
	}
	kube := localK3dClient(t)
	kubeconfig := k3dKubeconfigPath(t)
	if _, err := exec.LookPath("kubectl"); err != nil {
		t.Fatal("kubectl is required to read and write marker files in Minecraft Pods")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Minute)
	defer cancel()

	namespaces := kube.CoreV1().Namespaces()
	ns, err := namespaces.Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{GenerateName: "mine-easy-it-"},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("create integration namespace: %v", err)
	}
	// Namespace deletion removes the PVCs, so this also cleans up after failures.
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		err := namespaces.Delete(ctx, ns.Name, metav1.DeleteOptions{
			Preconditions: &metav1.Preconditions{UID: &ns.UID},
		})
		if err != nil && !apierrors.IsNotFound(err) {
			t.Errorf("delete integration namespace %s: %v", ns.Name, err)
			return
		}
		poll(t, ctx, "namespace deletion", 2*time.Minute, func(ctx context.Context) (bool, error) {
			_, err := namespaces.Get(ctx, ns.Name, metav1.GetOptions{})
			return absent(err)
		})
	})
	_, err = kube.CoreV1().ConfigMaps(ns.Name).Create(ctx, &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "mine-easy-servers"},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("create workload owner ConfigMap: %v", err)
	}

	t.Setenv("BASE_DOMAIN", ns.Name+".test")
	t.Setenv("EULA", "TRUE")
	t.Setenv("MINECRAFT_IMAGE", "itzg/minecraft-server:java25")
	t.Setenv("STORAGE_CLASS", "local-path")
	t.Setenv("BACKUP_STORAGE", "1Gi")
	manager := servers.New(kube, ns.Name)
	request := authenticatedAPI(t, ctx, manager)

	pods := kube.CoreV1().Pods(ns.Name)
	sets := kube.AppsV1().StatefulSets(ns.Name)
	services := kube.CoreV1().Services(ns.Name)
	claims := kube.CoreV1().PersistentVolumeClaims(ns.Name)

	// instance is one server created through the API; name is its resource name.
	type instance struct {
		config servers.Config
		path   string
		name   string
		pod    string
	}
	create := func(config servers.Config) instance {
		var created servers.Server
		request(ctx, http.MethodPost, "/api/servers", config, http.StatusCreated, &created)
		if created.ID == "" || created.Status != servers.Disabled || !reflect.DeepEqual(created.Config, config) {
			t.Fatalf("create %q did not return the requested disabled server", config.Name)
		}
		name := "mine-" + created.ID
		return instance{config: config, path: "/api/servers/" + created.ID, name: name, pod: name + "-0"}
	}
	status := func(ctx context.Context, s instance) servers.Server {
		var current servers.Server
		request(ctx, http.MethodGet, s.path, nil, http.StatusOK, &current)
		return current
	}
	waitForRunning := func(s instance, timeout time.Duration) {
		poll(t, ctx, s.pod+" Running", timeout, func(ctx context.Context) (bool, error) {
			current := status(ctx, s)
			if current.Status == servers.Failed {
				t.Fatalf("%s entered Failed: %s", s.pod, current.Error)
			}
			return current.Status == servers.Running, nil
		})
	}
	podUID := func(name string) string {
		pod, err := pods.Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			t.Fatalf("read Minecraft Pod %s: %v", name, err)
		}
		if pod.UID == "" || pod.DeletionTimestamp != nil {
			t.Fatalf("expected a live Minecraft Pod %s with a UID", name)
		}
		return string(pod.UID)
	}
	requireUID := func(name, want, why string) {
		if got := podUID(name); got != want {
			t.Fatalf("%s: Pod %s was replaced (%s -> %s)", why, name, want, got)
		}
	}
	waitForPodGone := func(name string) {
		poll(t, ctx, name+" deletion", 3*time.Minute, func(ctx context.Context) (bool, error) {
			_, err := pods.Get(ctx, name, metav1.GetOptions{})
			return absent(err)
		})
	}
	assertRoute := func(s instance, subdomain string) {
		service, err := services.Get(ctx, s.name, metav1.GetOptions{})
		if err != nil {
			t.Fatalf("read Minecraft Service %s: %v", s.name, err)
		}
		if want := subdomain + "." + ns.Name + ".test"; service.Annotations[routeAnnotation] != want {
			t.Fatalf("expected Service route %s, got %s", want, service.Annotations[routeAnnotation])
		}
	}
	// kubectl is given the dedicated kubeconfig and context explicitly.
	mcExec := func(pod, script string) (string, error) {
		cmd := exec.CommandContext(ctx, "kubectl", "--kubeconfig", kubeconfig, "--context", k3dContext,
			"--namespace", ns.Name, "exec", pod, "--container", "minecraft", "--", "sh", "-c", script)
		out, err := cmd.Output()
		return string(out), err
	}
	writeMarker := func(s instance, value string) {
		if _, err := mcExec(s.pod, "printf %s "+value+" > "+markerFile); err != nil {
			t.Fatalf("write marker into %s: %v", s.pod, err)
		}
	}
	readMarker := func(s instance) string {
		out, err := mcExec(s.pod, "cat "+markerFile)
		if err != nil {
			t.Fatalf("read marker from %s: %v", s.pod, err)
		}
		return out
	}
	backups := func(s instance) []servers.Backup {
		var list []servers.Backup
		request(ctx, http.MethodGet, s.path+"/backups", nil, http.StatusOK, &list)
		return list
	}

	first := create(servers.Config{
		Name: "Lifecycle Vanilla", Subdomain: "initial", Type: "VANILLA", Version: "26.4.1",
		Mode: "survival", Difficulty: "normal", MaxPlayers: 2, PVP: true,
		ViewDistance: 3, SimulationDistance: 3, SpawnProtection: 16,
		CPU: "1", Heap: "1G", Storage: "1Gi",
	})
	second := create(servers.Config{
		Name: "Lifecycle Peer", Subdomain: "peer", Type: "VANILLA", Version: "26.4.1",
		Mode: "survival", Difficulty: "normal", MaxPlayers: 2, PVP: true,
		ViewDistance: 3, SimulationDistance: 3, SpawnProtection: 16,
		CPU: "1", Heap: "1G", Storage: "1Gi",
	})

	// Start the first real Vanilla server and read its startup from the Pod logs.
	request(ctx, http.MethodPost, first.path+"/start", nil, http.StatusOK, nil)
	waitForRunning(first, 8*time.Minute)
	tail := int64(400)
	poll(t, ctx, "Vanilla 26.4.1 startup in Minecraft logs", 2*time.Minute, func(ctx context.Context) (bool, error) {
		logs, err := pods.GetLogs(first.pod, &corev1.PodLogOptions{
			Container: "minecraft", TailLines: &tail,
		}).DoRaw(ctx)
		if err != nil {
			return false, nil
		}
		// Container logs can contain generated secrets. Check only fixed markers.
		return bytes.Contains(logs, []byte("Starting minecraft server version 26.4.1")) &&
			bytes.Contains(logs, []byte(`)! For help, type "help"`)), nil
	})
	// The same startup line must be readable through the logs API.
	poll(t, ctx, "Done line through the logs API", 2*time.Minute, func(ctx context.Context) (bool, error) {
		var logs string
		request(ctx, http.MethodGet, first.path+"/logs?tailLines=5000", nil, http.StatusOK, &logs)
		if !strings.Contains(logs, "Starting minecraft server version 26.4.1") {
			return false, nil
		}
		for _, line := range strings.Split(logs, "\n") {
			if strings.Contains(line, "Done (") && strings.Contains(line, `)! For help, type "help"`) {
				t.Logf("logs API returned: %s", strings.TrimSpace(line))
				return true, nil
			}
		}
		return false, nil
	})
	assertRoute(first, first.config.Subdomain)
	firstUID := podUID(first.pod)

	// Stop and start the second server while the first keeps running.
	request(ctx, http.MethodPost, second.path+"/start", nil, http.StatusOK, nil)
	waitForRunning(second, 5*time.Minute)
	secondUID := podUID(second.pod)
	var stopped servers.Server
	request(ctx, http.MethodPost, second.path+"/stop", nil, http.StatusOK, &stopped)
	if stopped.Status != servers.Disabled {
		t.Fatal("stop did not disable the second server")
	}
	waitForPodGone(second.pod)
	requireUID(first.pod, firstUID, "stopping the second server")
	request(ctx, http.MethodPost, second.path+"/start", nil, http.StatusOK, nil)
	waitForRunning(second, 5*time.Minute)
	restartedUID := podUID(second.pod)
	if restartedUID == secondUID {
		t.Fatal("starting a stopped server did not create a new Pod")
	}
	secondUID = restartedUID
	requireUID(first.pod, firstUID, "starting the second server")

	// A route change applies immediately and does not restart the Pod.
	first.config.Subdomain = "updated"
	var routed servers.Server
	request(ctx, http.MethodPut, first.path, first.config, http.StatusOK, &routed)
	if routed.Config.Subdomain != "updated" || routed.Pending != nil {
		t.Fatal("route change did not take effect immediately")
	}
	assertRoute(first, "updated")
	requireUID(first.pod, firstUID, "route change")

	// Write marker v1, then take a manual backup. The backup stops only the first server.
	writeMarker(first, "v1")
	var manual servers.Backup
	request(ctx, http.MethodPost, first.path+"/backups", nil, http.StatusCreated, &manual)
	if manual.ID == "" || manual.Automatic {
		t.Fatal("manual backup response is not a manual backup")
	}
	if list := backups(first); len(list) != 1 || list[0].ID != manual.ID {
		t.Fatalf("expected only the manual backup after backup, got %d", len(list))
	}
	// The backup stops and restarts the first server, so its Pod changes.
	waitForRunning(first, 5*time.Minute)
	firstUID = podUID(first.pod)
	requireUID(second.pod, secondUID, "backing up the first server")

	// A pending edit while running must not restart the Pod until a restart applies it.
	first.config.MaxPlayers = 3
	var pending servers.Server
	request(ctx, http.MethodPut, first.path, first.config, http.StatusOK, &pending)
	if pending.Pending == nil || pending.Pending.MaxPlayers != 3 || pending.Config.MaxPlayers != 2 {
		t.Fatal("pending edit was not kept separate from the running config")
	}
	requireUID(first.pod, firstUID, "pending edit")
	if got := readMarker(first); got != "v1" {
		t.Fatalf("marker changed after pending edit: %q", got)
	}

	// Restart takes an automatic backup first, then applies the pending config.
	var applied servers.Server
	request(ctx, http.MethodPost, first.path+"/restart", nil, http.StatusOK, &applied)
	if applied.Pending != nil || applied.Config.MaxPlayers != 3 {
		t.Fatal("restart did not apply the pending config")
	}
	waitForRunning(first, 5*time.Minute)
	var automatic []servers.Backup
	for _, b := range backups(first) {
		if b.Automatic {
			automatic = append(automatic, b)
		}
	}
	if len(automatic) != 1 {
		t.Fatalf("expected one automatic pre-apply backup, got %d", len(automatic))
	}
	if got := envValue(t, ctx, sets, first.name, "MAX_PLAYERS"); got != "3" {
		t.Fatalf("StatefulSet MAX_PLAYERS = %q after apply, want 3", got)
	}
	restartedFirstUID := podUID(first.pod)
	if restartedFirstUID == firstUID {
		t.Fatal("restart did not replace the Pod")
	}
	firstUID = restartedFirstUID

	// Whitelist and op go to the running Pod over RCON. The Pod must keep its UID, and the files
	// the server writes on the volume must show the change. Notch and jeb_ are real accounts, so
	// online-mode lookups succeed.
	// rconLocal is the local end of a port-forward to rconPodUID; a backup or restart replaces the Pod.
	var rconLocal, rconPodUID string
	manager.SetRCONAddress(func(string) string { return rconLocal })
	forwardRCON := func(s instance) {
		t.Helper()
		pod, err := pods.Get(ctx, s.pod, metav1.GetOptions{})
		if err != nil {
			t.Fatalf("read Minecraft Pod %s: %v", s.pod, err)
		}
		rconPodUID = string(pod.UID)
		port := freePort(t)
		cmd := exec.Command("kubectl", "--kubeconfig", kubeconfig, "--context", k3dContext,
			"--namespace", ns.Name, "port-forward", "pod/"+s.pod, fmt.Sprintf("%d:25575", port))
		if err := cmd.Start(); err != nil {
			t.Fatalf("start RCON port-forward to %s: %v", s.pod, err)
		}
		t.Cleanup(func() {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		})
		rconLocal = fmt.Sprintf("127.0.0.1:%d", port)
		secret, err := kube.CoreV1().Secrets(ns.Name).Get(ctx, s.name+"-rcon", metav1.GetOptions{})
		if err != nil {
			t.Fatalf("read RCON Secret for %s: %v", s.name, err)
		}
		poll(t, ctx, "RCON login through port-forward to "+s.pod, 2*time.Minute, func(ctx context.Context) (bool, error) {
			conn, err := rcon.Dial(ctx, rconLocal, string(secret.Data["password"]))
			if err != nil {
				return false, nil
			}
			defer conn.Close()
			_, err = conn.Execute(ctx, "list")
			return err == nil, nil
		})
	}
	requirePlayerFiles := func(s instance, whitelisted, op string) {
		t.Helper()
		whitelist, err := mcExec(s.pod, "cat /data/whitelist.json")
		if err != nil || !strings.Contains(whitelist, `"name": "`+whitelisted+`"`) {
			t.Fatalf("whitelist.json in %s does not list %s: %v\n%s", s.pod, whitelisted, err, whitelist)
		}
		ops, err := mcExec(s.pod, "cat /data/ops.json")
		if err != nil || !strings.Contains(ops, `"name": "`+op+`"`) {
			t.Fatalf("ops.json in %s does not list %s: %v\n%s", s.pod, op, err, ops)
		}
	}
	forwardRCON(first)
	var players servers.PlayersStatus
	request(ctx, http.MethodPut, first.path+"/players", servers.Players{
		WhitelistEnabled: true, Whitelist: []string{"Notch"}, Ops: []string{"jeb_"},
	}, http.StatusOK, &players)
	if !players.Applied || players.Error != "" {
		t.Fatalf("players on a running server = %+v, want applied without error", players)
	}
	requireUID(first.pod, firstUID, "whitelist and op edit")
	requirePlayerFiles(first, "Notch", "jeb_")

	// Write marker v2 after the backup, then restore the manual backup.
	writeMarker(first, "v2")
	request(ctx, http.MethodPost, first.path+"/backups/"+manual.ID+"/restore", nil, http.StatusOK, nil)
	waitForRunning(first, 5*time.Minute)
	if got := readMarker(first); got != "v1" {
		t.Fatalf("restored marker = %q, want the backup state v1", got)
	}
	restored := status(ctx, first)
	if restored.Config.MaxPlayers != 2 || restored.Pending != nil {
		t.Fatal("restore did not return the backup config")
	}
	requireUID(second.pod, secondUID, "restoring the first server")

	// Delete both backups. The automatic one remains until it is removed explicitly.
	request(ctx, http.MethodDelete, first.path+"/backups/"+manual.ID, nil, http.StatusOK, nil)
	if list := backups(first); len(list) != 1 || list[0].ID != automatic[0].ID {
		t.Fatal("deleting the manual backup removed the wrong backup")
	}
	request(ctx, http.MethodDelete, first.path+"/backups/"+automatic[0].ID, nil, http.StatusOK, nil)
	if list := backups(first); len(list) != 0 {
		t.Fatalf("expected no backups after deletion, got %d", len(list))
	}

	// After a restart the new Pod has no applied state until reconciliation pushes it again.
	request(ctx, http.MethodPost, first.path+"/restart", nil, http.StatusOK, nil)
	waitForRunning(first, 8*time.Minute)
	playersPodUID := podUID(first.pod)
	if playersPodUID == firstUID {
		t.Fatal("restart did not replace the Pod for the players check")
	}
	firstUID = playersPodUID
	forwardRCON(first)
	request(ctx, http.MethodGet, first.path+"/players", nil, http.StatusOK, &players)
	if players.Applied {
		t.Fatal("players reported applied on a Pod that has not been synced")
	}
	// The first reconciliation of the day also starts the automatic daily backup, which stops
	// and restarts the Pod. Keep reconciling and move the forward to whichever Pod is running.
	poll(t, ctx, "players applied after reconciliation", 10*time.Minute, func(ctx context.Context) (bool, error) {
		if err := manager.Reconcile(ctx); err != nil {
			return false, err
		}
		request(ctx, http.MethodGet, first.path+"/players", nil, http.StatusOK, &players)
		// The first reconciliation may also start a daily backup on the second server; wait for it too.
		if players.Applied && status(ctx, second).Status == servers.Running {
			return true, nil
		}
		if status(ctx, first).Status == servers.Running {
			if pod, err := pods.Get(ctx, first.pod, metav1.GetOptions{}); err == nil && string(pod.UID) != rconPodUID {
				forwardRCON(first)
			}
		}
		return false, nil
	})
	if players.Error != "" {
		t.Fatalf("players after restart: %+v", players)
	}
	requirePlayerFiles(first, "Notch", "jeb_")

	// Delete both servers and wait for the reconciliation that finishes asynchronous deletion.
	for _, s := range []instance{first, second} {
		request(ctx, http.MethodDelete, s.path, map[string]string{"confirmation": s.config.Name}, http.StatusOK, nil)
	}
	poll(t, ctx, "server resource deletion", 3*time.Minute, func(ctx context.Context) (bool, error) {
		// Production runs this reconciliation periodically to finish asynchronous deletions.
		if err := manager.Reconcile(ctx); err != nil {
			return false, err
		}
		for _, s := range []instance{first, second} {
			_, err := kube.CoreV1().ConfigMaps(ns.Name).Get(ctx, s.name+"-settings", metav1.GetOptions{})
			if !apierrors.IsNotFound(err) {
				return false, err
			}
		}
		return true, nil
	})
	for _, s := range []instance{first, second} {
		request(ctx, http.MethodGet, s.path, nil, http.StatusNotFound, nil)
		assertAbsent(t, "StatefulSet", func() error {
			_, err := sets.Get(ctx, s.name, metav1.GetOptions{})
			return err
		})
		assertAbsent(t, "Service", func() error {
			_, err := services.Get(ctx, s.name, metav1.GetOptions{})
			return err
		})
		assertAbsent(t, "Pod", func() error {
			_, err := pods.Get(ctx, s.pod, metav1.GetOptions{})
			return err
		})
		for _, suffix := range []string{"-world", "-backup"} {
			assertAbsent(t, suffix+" PVC", func() error {
				_, err := claims.Get(ctx, s.name+suffix, metav1.GetOptions{})
				return err
			})
		}
	}
}

// envValue reads an environment variable from the server's StatefulSet template.
func envValue(t *testing.T, ctx context.Context, sets appsclient.StatefulSetInterface, name, key string) string {
	t.Helper()
	set, err := sets.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("read StatefulSet %s: %v", name, err)
	}
	for _, env := range set.Spec.Template.Spec.Containers[0].Env {
		if env.Name == key {
			return env.Value
		}
	}
	return ""
}

func k3dKubeconfigPath(t *testing.T) string {
	t.Helper()
	home := os.Getenv("HOME")
	if !filepath.IsAbs(home) {
		t.Fatal("HOME must name an absolute path")
	}
	return filepath.Join(home, ".kube", "mine-easy-k3d.yaml")
}

func localK3dClient(t *testing.T) *kubernetes.Clientset {
	t.Helper()
	config, err := clientcmd.LoadFromFile(k3dKubeconfigPath(t))
	if err != nil {
		t.Fatal("could not load $HOME/.kube/mine-easy-k3d.yaml")
	}
	selected := config.Contexts[k3dContext]
	if selected == nil {
		t.Fatal("dedicated kubeconfig is missing context " + k3dContext)
	}
	cluster := config.Clusters[selected.Cluster]
	user := config.AuthInfos[selected.AuthInfo]
	if cluster == nil || cluster.Server != k3dServer || cluster.ProxyURL != "" ||
		cluster.InsecureSkipTLSVerify || user == nil || user.Exec != nil || user.AuthProvider != nil {
		t.Fatal("expected a direct, TLS-verified k3d endpoint at " + k3dServer + " with static credentials")
	}
	restConfig, err := clientcmd.NewNonInteractiveClientConfig(*config, k3dContext, &clientcmd.ConfigOverrides{}, nil).ClientConfig()
	if err != nil || restConfig.Host != k3dServer {
		t.Fatal("could not resolve the dedicated k3d client configuration")
	}
	restConfig.Proxy = func(*http.Request) (*url.URL, error) { return nil, nil }
	restConfig.Timeout = 15 * time.Second
	kube, err := kubernetes.NewForConfig(restConfig)
	if err != nil {
		t.Fatal("could not initialize the dedicated k3d client")
	}
	return kube
}

func authenticatedAPI(t *testing.T, ctx context.Context, manager *servers.Manager) func(context.Context, string, string, any, int, any) {
	t.Helper()
	password := rand.Text()
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal("could not hash test password")
	}
	server := httptest.NewTLSServer(httpapi.New(manager, string(hash)))
	t.Cleanup(server.Close)
	client := server.Client()
	client.Jar, err = cookiejar.New(nil)
	if err != nil {
		t.Fatal("could not create session cookie jar")
	}
	client.Timeout = 60 * time.Second

	request := func(ctx context.Context, method, path string, body any, wantStatus int, result any) {
		t.Helper()
		var payload []byte
		if body != nil {
			payload, err = json.Marshal(body)
			if err != nil {
				t.Fatalf("%s %s: could not encode request", method, path)
			}
		}
		req, err := http.NewRequestWithContext(ctx, method, server.URL+path, bytes.NewReader(payload))
		if err != nil {
			t.Fatalf("%s %s: could not create request", method, path)
		}
		req.Header.Set("Origin", server.URL)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: request failed: %v", method, path, err)
		}
		defer res.Body.Close()
		if res.StatusCode != wantStatus {
			t.Fatalf("%s %s: got HTTP %d, want %d", method, path, res.StatusCode, wantStatus)
		}
		if text, ok := result.(*string); ok {
			body, err := io.ReadAll(res.Body)
			if err != nil {
				t.Fatalf("%s %s: could not read response: %v", method, path, err)
			}
			*text = string(body)
		} else if result != nil && json.NewDecoder(res.Body).Decode(result) != nil {
			t.Fatalf("%s %s: could not decode response", method, path)
		}
	}
	request(ctx, http.MethodGet, "/api/servers", nil, http.StatusUnauthorized, nil)
	request(ctx, http.MethodPost, "/api/login", map[string]string{"password": password}, http.StatusOK, nil)
	return request
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func poll(t *testing.T, ctx context.Context, description string, timeout time.Duration, condition wait.ConditionWithContextFunc) {
	t.Helper()
	if err := wait.PollUntilContextTimeout(ctx, time.Second, timeout, true, condition); err != nil {
		t.Fatalf("wait for %s: %v", description, err)
	}
}

func absent(err error) (bool, error) {
	if apierrors.IsNotFound(err) {
		return true, nil
	}
	return false, err
}

func assertAbsent(t *testing.T, resource string, lookup func() error) {
	t.Helper()
	if err := lookup(); !apierrors.IsNotFound(err) {
		t.Errorf("expected %s to be deleted, got %v", resource, err)
	}
}
