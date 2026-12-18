package servers_test

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/tkjftkjf/mine-easy/internal/servers"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

// logPod is the StatefulSet pod of a server, labelled as the Manager labels its pods.
func logPod(id string) *corev1.Pod {
	return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{
		Name: "mine-" + id + "-0", Namespace: namespace,
		Labels: map[string]string{"app.kubernetes.io/managed-by": "mine-easy", "mine-easy.io/server-id": id},
	}}
}

func TestLogsReadsGameContainerWithOptions(t *testing.T) {
	t.Setenv("BASE_DOMAIN", "mine.gistory.me.kr")
	t.Setenv("EULA", "TRUE")
	ctx := context.Background()
	client := fake.NewSimpleClientset(anchor("owner-uid"))
	manager := servers.New(client, namespace)
	server := create(t, manager, "alpha")
	_, err := manager.Action(ctx, server.ID, "start")
	must(t, err)
	_, err = client.CoreV1().Pods(namespace).Create(ctx, logPod(server.ID), metav1.CreateOptions{})
	must(t, err)

	stream, err := manager.Logs(ctx, server.ID, servers.LogOptions{TailLines: 42, Previous: true})
	must(t, err)
	defer stream.Close()
	body, err := io.ReadAll(stream)
	must(t, err)
	if string(body) != "fake logs" {
		t.Fatalf("log body = %q, want %q", body, "fake logs")
	}

	var found bool
	for _, action := range client.Actions() {
		get, ok := action.(k8stesting.GenericAction)
		if !ok || action.GetSubresource() != "log" {
			continue
		}
		opts, ok := get.GetValue().(*corev1.PodLogOptions)
		if !ok {
			t.Fatalf("log action value = %T, want *PodLogOptions", get.GetValue())
		}
		if opts.Container != "minecraft" || opts.TailLines == nil || *opts.TailLines != 42 || !opts.Previous || opts.Follow {
			t.Fatalf("log options = %+v, want container minecraft, tail 42, previous, no follow", opts)
		}
		found = true
	}
	if !found {
		t.Fatal("no pod log request reached the API server")
	}
}

func TestLogsErrors(t *testing.T) {
	t.Setenv("BASE_DOMAIN", "mine.gistory.me.kr")
	t.Setenv("EULA", "TRUE")
	ctx := context.Background()
	client := fake.NewSimpleClientset(anchor("owner-uid"))
	manager := servers.New(client, namespace)

	stopped := create(t, manager, "stopped")
	if _, err := manager.Logs(ctx, stopped.ID, servers.LogOptions{}); !errors.Is(err, servers.ErrConflict) {
		t.Fatalf("stopped server error = %v, want ErrConflict", err)
	}

	running := create(t, manager, "running")
	_, err := manager.Action(ctx, running.ID, "start")
	must(t, err)
	if _, err := manager.Logs(ctx, running.ID, servers.LogOptions{}); !errors.Is(err, servers.ErrNotFound) {
		t.Fatalf("missing pod error = %v, want ErrNotFound", err)
	}

	foreign := logPod(running.ID)
	foreign.Labels = nil
	_, err = client.CoreV1().Pods(namespace).Create(ctx, foreign, metav1.CreateOptions{})
	must(t, err)
	if _, err := manager.Logs(ctx, running.ID, servers.LogOptions{}); !errors.Is(err, servers.ErrConflict) {
		t.Fatalf("foreign pod error = %v, want ErrConflict", err)
	}

	if _, err := manager.Logs(ctx, "../other", servers.LogOptions{}); !errors.Is(err, servers.ErrNotFound) {
		t.Fatalf("invalid id error = %v, want ErrNotFound", err)
	}
}
