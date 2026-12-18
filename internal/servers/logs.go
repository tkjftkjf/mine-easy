package servers

import (
	"context"
	"fmt"
	"io"

	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// LogOptions are the pod log options the API exposes.
type LogOptions struct {
	TailLines int64
	Follow    bool
	Previous  bool
}

// Logs opens the game container log of the server's pod. The caller must close the stream.
func (m *Manager) Logs(ctx context.Context, id string, options LogOptions) (io.ReadCloser, error) {
	m.mu.Lock()
	_, s, err := m.load(ctx, id)
	m.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if !s.Enabled {
		return nil, fmt.Errorf("%w: server %s is stopped", ErrConflict, id)
	}
	pods := m.client.CoreV1().Pods(m.namespace)
	pod, err := pods.Get(ctx, resourceName(id)+"-0", meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, fmt.Errorf("%w: server %s has no pod", ErrNotFound, id)
	}
	if err != nil {
		return nil, err
	}
	if err := requireOwner(pod, id); err != nil {
		return nil, err
	}
	if pod.Status.Phase == core.PodPending {
		return nil, fmt.Errorf("%w: server %s is still starting", ErrConflict, id)
	}
	return pods.GetLogs(pod.Name, &core.PodLogOptions{
		Container: "minecraft", TailLines: &options.TailLines, Follow: options.Follow, Previous: options.Previous,
	}).Stream(ctx)
}
