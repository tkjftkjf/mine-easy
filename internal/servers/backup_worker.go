package servers

import (
	"context"
	"fmt"
	"regexp"
	"time"

	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
)

const (
	workerLabel = "mine-easy.io/backup-operation"
	workerImage = "busybox:1.37.0"
	workerPoll  = 500 * time.Millisecond
)

var validOperationID = regexp.MustCompile(`^[a-z2-7]{26}$`)

// The archive is published by rename only after tar succeeds.
const backupScript = `
archive="/backup/$1.tar"
temporary="$archive.partial"
if test ! -e "$archive"; then
trap 'rm -f "$temporary"' EXIT
tar -C /world --exclude=./.mine-easy-restore --exclude=./lost+found -cf "$temporary" .
mv "$temporary" "$archive"
fi
`

// Only the offline apply worker gets write access. A retry after rename is a no-op.
const checkFileScript = `
test ! -L /world/config
cd /world/config
test ! -L "${2%%/*}" && test ! -L "$2" && test -f "$2" || exit 1
test "$(stat -c %h "$2")" = 1
current=$(sha256sum "$2")
current=${current%% *}
if test "$current" = "$4" && test -f "/backup/$1.tar"; then exit 0; fi
if test "$current" != "$3"; then
  echo 'Config file changed. Cancel the pending edit and reload.' > /dev/termination-log
  exit 1
fi
`

const applyFileScript = `
tmp=$(mktemp "$2.XXXXXX")
trap 'rm -f "$tmp"' EXIT
printf '%s' "$EDIT_CONTENT" > "$tmp"
check=$(sha256sum "$tmp")
test "${check%% *}" = "$4"
chown "$(stat -c %u:%g "$2")" "$tmp"
chmod "$(stat -c %a "$2")" "$tmp"
mv -f "$tmp" "$2"
`

// A failed or interrupted restore keeps originals in the transaction directory.
// The next restore rolls back an unfinished transaction before staging its input.
const restoreScript = `
transaction=/world/.mine-easy-restore
old="$transaction/old"
staged="$transaction/staged"

move_entries() {
    from=$1
    to=$2
    for entry in "$from"/* "$from"/.[!.]* "$from"/..?*; do
        test -e "$entry" || test -L "$entry" || continue
        case "$entry" in
            /world/.mine-easy-restore|/world/lost+found) continue ;;
        esac
        mv "$entry" "$to/"
    done
}
rollback() {
    if test -d "$transaction/installing"; then
        for entry in /world/* /world/.[!.]* /world/..?*; do
            test -e "$entry" || test -L "$entry" || continue
            case "$entry" in
                /world/.mine-easy-restore|/world/lost+found) continue ;;
            esac
            rm -rf "$entry" || return 1
        done
        rmdir "$transaction/installing" || return 1
    fi
    if test -d "$transaction/moving"; then
        move_entries "$old" /world || return 1
        rmdir "$transaction/moving" || return 1
    fi
}
if test -d "$transaction" && test ! -d "$transaction/complete"; then
    rollback
fi
rm -rf "$transaction"
mkdir -p "$old" "$staged"
tar -C "$staged" -xpf "/backup/$1.tar"
test ! -e "$staged/.mine-easy-restore" && test ! -L "$staged/.mine-easy-restore"
test ! -e "$staged/lost+found" && test ! -L "$staged/lost+found"
trap 'code=$?; trap - EXIT; if test "$code" -ne 0; then rollback; fi; exit "$code"' EXIT
mkdir "$transaction/moving"
move_entries /world "$old"
mkdir "$transaction/installing"
move_entries "$staged" /world
mkdir "$transaction/complete"
`

const deleteBackupScript = `
archive="/backup/$1.tar"
tomb="$archive.deleted"
if test -e "$archive"; then
    mv "$archive" "$tomb"
fi
rm -f "$tomb"
`

func workerName(id string, op backupOperation) string {
	return resourceName(id) + "-backup-worker"
}

func (m *Manager) workerPod(id string, op backupOperation) (*core.Pod, error) {
	var script string
	switch op.Kind {
	case "backup":
		script = backupScript
	case "restore":
		script = restoreScript
	case "delete":
		script = deleteBackupScript
	default:
		return nil, fmt.Errorf("unknown backup operation %q", op.Kind)
	}
	if !validOperationID.MatchString(op.Backup.ID) || !validOperationID.MatchString(op.ID) {
		return nil, fmt.Errorf("invalid backup operation identifier")
	}
	token, allowEscalation := false, false
	deadline := int64(20 * 60)
	name := resourceName(id)
	// Deliberately omit managedLabel so neither the Service nor StatefulSet selects the worker.
	pod := &core.Pod{
		ObjectMeta: meta.ObjectMeta{Name: workerName(id, op), Labels: map[string]string{
			idLabel: id, workerLabel: op.ID,
		}},
		Spec: core.PodSpec{
			AutomountServiceAccountToken: &token,
			RestartPolicy:                core.RestartPolicyNever, ActiveDeadlineSeconds: &deadline,
			Containers: []core.Container{{
				Name: "backup", Image: workerImage,
				Command:         []string{"/bin/sh", "-ec", script, "backup-worker", op.Backup.ID},
				SecurityContext: &core.SecurityContext{AllowPrivilegeEscalation: &allowEscalation},
				VolumeMounts: []core.VolumeMount{
					{Name: "world", MountPath: "/world", ReadOnly: op.Kind != "restore"},
					{Name: "backup", MountPath: "/backup", ReadOnly: op.Kind == "restore"},
				},
			}},
			Volumes: []core.Volume{
				{Name: "world", VolumeSource: core.VolumeSource{
					PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: name + "-world"},
				}},
				{Name: "backup", VolumeSource: core.VolumeSource{
					PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: name + "-backup"},
				}},
			},
		},
	}
	if e := op.Edit; e != nil {
		if !op.ApplyPending || op.Kind != "backup" || !configPath.MatchString(e.Path) {
			return nil, ErrInvalid
		}
		c := &pod.Spec.Containers[0]
		c.Command[2] = checkFileScript + backupScript + applyFileScript
		c.Command = append(c.Command, e.Path, e.Original, e.Digest)
		c.VolumeMounts[0].ReadOnly = false
		c.Env = []core.EnvVar{{Name: "EDIT_CONTENT", ValueFrom: &core.EnvVarSource{ConfigMapKeyRef: &core.ConfigMapKeySelector{LocalObjectReference: core.LocalObjectReference{Name: settingsName(id)}, Key: editKey}}}}
	}
	return pod, nil
}

func (m *Manager) offline(ctx context.Context, id string) error {
	_, s, err := m.load(ctx, id)
	if err != nil {
		return err
	}
	s.Enabled = false
	if err := m.sync(ctx, id, s); err != nil {
		return err
	}
	name := resourceName(id)
	return wait.PollUntilContextTimeout(ctx, workerPoll, 5*time.Minute, true, func(ctx context.Context) (bool, error) {
		set, err := m.client.AppsV1().StatefulSets(m.namespace).Get(ctx, name, meta.GetOptions{})
		if err != nil {
			return false, err
		}
		if set.Status.ObservedGeneration < set.Generation || set.Status.Replicas != 0 {
			return false, nil
		}
		pods, err := m.client.CoreV1().Pods(m.namespace).List(ctx, meta.ListOptions{})
		if err != nil {
			return false, err
		}
		for _, pod := range pods.Items {
			if pod.Name == name+"-0" {
				return false, nil
			}
			for _, volume := range pod.Spec.Volumes {
				claim := volume.PersistentVolumeClaim
				if claim != nil && (claim.ClaimName == name+"-world" || claim.ClaimName == name+"-backup") {
					return false, nil
				}
			}
		}
		return true, nil
	})
}

// A non-nil second error indicates an uncertain worker outcome. Keep the
// operation reserved and let reconciliation recheck the Pod.
func (m *Manager) runWorker(ctx context.Context, id string, op backupOperation) (error, error) {
	desired, err := m.workerPod(id, op)
	if err != nil {
		return err, nil
	}
	pods := m.client.CoreV1().Pods(m.namespace)
	pod, err := pods.Get(ctx, desired.Name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		if err := m.offline(ctx, id); err != nil {
			return fmt.Errorf("take server offline: %w", err), nil
		}
		pod, err = pods.Create(ctx, desired, meta.CreateOptions{})
		if apierrors.IsForbidden(err) || apierrors.IsInvalid(err) {
			return fmt.Errorf("create backup worker: %w", err), nil
		}
	}
	if err != nil {
		return nil, err
	}
	if pod.Labels[idLabel] != id || pod.Labels[workerLabel] != op.ID {
		return fmt.Errorf("%w: unexpected maintenance Pod %s", ErrConflict, pod.Name), nil
	}
	var failure error
	err = wait.PollUntilContextTimeout(ctx, workerPoll, 22*time.Minute, true, func(ctx context.Context) (bool, error) {
		pod, err := pods.Get(ctx, desired.Name, meta.GetOptions{})
		if apierrors.IsNotFound(err) {
			failure = fmt.Errorf("%s worker disappeared before reporting a result", op.Kind)
			return true, nil
		}
		if err != nil {
			return false, err
		}
		if pod.Labels[idLabel] != id || pod.Labels[workerLabel] != op.ID {
			return false, fmt.Errorf("%w: maintenance Pod identity changed", ErrConflict)
		}
		switch pod.Status.Phase {
		case core.PodSucceeded:
			return true, nil
		case core.PodFailed:
			failure = fmt.Errorf("%s worker failed: %s %s", op.Kind, pod.Status.Reason, pod.Status.Message)
			for _, container := range pod.Status.ContainerStatuses {
				if state := container.State.Terminated; state != nil {
					failure = fmt.Errorf("%w (%s, exit %d): %s", failure, state.Reason, state.ExitCode, state.Message)
				}
			}
			return true, nil
		}
		return false, nil
	})
	return failure, err
}

func (m *Manager) removeWorker(ctx context.Context, id string, op backupOperation) error {
	pods := m.client.CoreV1().Pods(m.namespace)
	name := workerName(id, op)
	pod, err := pods.Get(ctx, name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if pod.Labels[idLabel] != id || pod.Labels[workerLabel] != op.ID {
		// This operation never owned the Pod.
		return nil
	}
	uid := pod.UID
	if err := pods.Delete(ctx, name, meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &uid}}); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	return wait.PollUntilContextTimeout(ctx, workerPoll, 2*time.Minute, true, func(ctx context.Context) (bool, error) {
		_, err := pods.Get(ctx, name, meta.GetOptions{})
		if apierrors.IsNotFound(err) {
			return true, nil
		}
		return false, err
	})
}
