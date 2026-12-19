package servers

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/util/retry"
)

const templateRevision = "mine-easy.io/workload-revision"

const iconMountPath = "/config-icon"

var heapPattern = regexp.MustCompile(`^([1-9][0-9]{0,8})([kKmMgG])(?:i)?$`)

func heapMemory(heap string) (resource.Quantity, error) {
	parts := heapPattern.FindStringSubmatch(heap)
	if parts == nil {
		return resource.Quantity{}, fmt.Errorf("%w: heap must be a positive JVM size such as 2G", ErrInvalid)
	}
	q, err := resource.ParseQuantity(parts[1] + strings.ToUpper(parts[2]) + "i")
	if err != nil {
		return resource.Quantity{}, err
	}
	q.Add(resource.MustParse("512Mi"))
	return q, nil
}

type resourceClient[T meta.Object] interface {
	Get(context.Context, string, meta.GetOptions) (T, error)
	Create(context.Context, T, meta.CreateOptions) (T, error)
	Update(context.Context, T, meta.UpdateOptions) (T, error)
	Delete(context.Context, string, meta.DeleteOptions) error
}

func ensure[T meta.Object](ctx context.Context, client resourceClient[T], id string, desired T, update func(T) (bool, error)) error {
	return retry.OnError(retry.DefaultRetry, func(err error) bool {
		return apierrors.IsConflict(err) || apierrors.IsAlreadyExists(err)
	}, func() error {
		current, err := client.Get(ctx, desired.GetName(), meta.GetOptions{})
		if apierrors.IsNotFound(err) {
			_, err = client.Create(ctx, desired, meta.CreateOptions{})
			return err
		}
		if err != nil {
			return err
		}
		if err := requireOwner(current, id); err != nil {
			return err
		}
		if current.GetDeletionTimestamp() != nil {
			return fmt.Errorf("resource %s is being deleted", current.GetName())
		}
		changed, err := update(current)
		if err != nil || !changed {
			return err
		}
		_, err = client.Update(ctx, current, meta.UpdateOptions{})
		return err
	})
}

func (m *Manager) sync(ctx context.Context, id string, s settings) error {
	coreClient := m.client.CoreV1()
	anchor, err := coreClient.ConfigMaps(m.namespace).Get(ctx, anchorName, meta.GetOptions{})
	if err != nil {
		return fmt.Errorf("read workload owner: %w", err)
	}
	if anchor.DeletionTimestamp != nil {
		return fmt.Errorf("workload owner is being deleted")
	}

	name := resourceName(id)
	selector := ownership(id)
	for _, volume := range []struct{ suffix, size string }{
		{"-world", s.Config.Storage}, {"-backup", m.backupStorage},
	} {
		size, err := resource.ParseQuantity(volume.size)
		if err != nil {
			return err
		}
		claim := &core.PersistentVolumeClaim{
			ObjectMeta: meta.ObjectMeta{Name: name + volume.suffix, Labels: selector},
			Spec: core.PersistentVolumeClaimSpec{
				AccessModes: []core.PersistentVolumeAccessMode{core.ReadWriteOnce},
				Resources:   core.VolumeResourceRequirements{Requests: core.ResourceList{core.ResourceStorage: size}},
			},
		}
		if m.storageClass != "" {
			claim.Spec.StorageClassName = &m.storageClass
		}
		if err := ensure(ctx, coreClient.PersistentVolumeClaims(m.namespace), id, claim, func(current *core.PersistentVolumeClaim) (bool, error) {
			requested := current.Spec.Resources.Requests[core.ResourceStorage]
			if requested.Cmp(size) >= 0 || volume.suffix == "-backup" {
				return false, nil
			}
			if current.Spec.Resources.Requests == nil {
				current.Spec.Resources.Requests = make(core.ResourceList)
			}
			current.Spec.Resources.Requests[core.ResourceStorage] = size
			return true, nil
		}); err != nil {
			return fmt.Errorf("ensure PVC %s: %w", claim.Name, err)
		}
	}

	// Created once and never rotated; the pod reads it through RCON_PASSWORD.
	rconSecret := &core.Secret{
		ObjectMeta: meta.ObjectMeta{Name: rconSecretName(id), Labels: selector},
		Data:       map[string][]byte{"password": []byte(rand.Text())},
	}
	if err := ensure(ctx, coreClient.Secrets(m.namespace), id, rconSecret, func(*core.Secret) (bool, error) {
		return false, nil
	}); err != nil {
		return fmt.Errorf("ensure RCON Secret: %w", err)
	}

	service := &core.Service{
		ObjectMeta: meta.ObjectMeta{Name: name, Labels: selector,
			Annotations: map[string]string{routeAnnotation: m.hostname(s.Config)}},
		Spec: core.ServiceSpec{
			Type: core.ServiceTypeClusterIP, Selector: selector,
			Ports: []core.ServicePort{{Name: "minecraft", Port: 25565, Protocol: core.ProtocolTCP}},
		},
	}
	if err := ensure(ctx, coreClient.Services(m.namespace), id, service, func(current *core.Service) (bool, error) {
		host := service.Annotations[routeAnnotation]
		if current.Annotations[routeAnnotation] == host && reflect.DeepEqual(current.Spec.Selector, selector) {
			return false, nil
		}
		if current.Annotations == nil {
			current.Annotations = make(map[string]string)
		}
		current.Annotations[routeAnnotation] = host
		current.Spec.Selector = selector
		return true, nil
	}); err != nil {
		return fmt.Errorf("ensure Service: %w", err)
	}

	desired, err := m.workload(id, anchor, s)
	if err != nil {
		return err
	}
	err = ensure(ctx, m.client.AppsV1().StatefulSets(m.namespace), id, desired, func(current *apps.StatefulSet) (bool, error) {
		if !reflect.DeepEqual(current.Spec.Selector, desired.Spec.Selector) || current.Spec.ServiceName != name {
			return false, fmt.Errorf("%w: unexpected identity for StatefulSet %s", ErrConflict, name)
		}
		for _, owner := range current.OwnerReferences {
			if owner.Kind != "ConfigMap" || owner.Name != anchorName || owner.APIVersion != "v1" {
				return false, fmt.Errorf("%w: unexpected owner for StatefulSet %s", ErrConflict, name)
			}
		}
		changed := false
		if !reflect.DeepEqual(current.OwnerReferences, desired.OwnerReferences) {
			current.OwnerReferences = desired.OwnerReferences
			changed = true
		}
		if current.Spec.RevisionHistoryLimit == nil || *current.Spec.RevisionHistoryLimit != *desired.Spec.RevisionHistoryLimit {
			current.Spec.RevisionHistoryLimit = desired.Spec.RevisionHistoryLimit
			changed = true
		}
		if current.Spec.Replicas == nil || *current.Spec.Replicas != *desired.Spec.Replicas {
			current.Spec.Replicas = desired.Spec.Replicas
			changed = true
		}
		if current.Spec.Template.Annotations[templateRevision] != desired.Spec.Template.Annotations[templateRevision] {
			current.Spec.Template = desired.Spec.Template
			changed = true
		}
		return changed, nil
	})
	if err != nil {
		return fmt.Errorf("ensure StatefulSet: %w", err)
	}
	return nil
}

func (m *Manager) workload(id string, anchor *core.ConfigMap, s settings) (*apps.StatefulSet, error) {
	c := s.Config
	memory, err := heapMemory(c.Heap)
	if err != nil {
		return nil, err
	}
	cpu, err := resource.ParseQuantity(c.CPU)
	if err != nil {
		return nil, err
	}

	replicas := int32(0)
	if s.Enabled && !s.RestoreBlocked && m.eula {
		replicas = 1
	}
	name := resourceName(id)
	selector := ownership(id)
	env := []core.EnvVar{
		{Name: "EULA", Value: strings.ToUpper(strconv.FormatBool(m.eula))},
		{Name: "TYPE", Value: c.Type},
		{Name: "VERSION", Value: c.Version},
		{Name: "MODE", Value: c.Mode},
		{Name: "DIFFICULTY", Value: c.Difficulty},
		{Name: "SEED", Value: c.Seed},
		{Name: "PVP", Value: strconv.FormatBool(c.PVP)},
		{Name: "HARDCORE", Value: strconv.FormatBool(c.Hardcore)},
		{Name: "SPAWN_PROTECTION", Value: strconv.Itoa(c.SpawnProtection)},
		{Name: "ALLOW_FLIGHT", Value: strconv.FormatBool(c.AllowFlight)},
		{Name: "MOTD", Value: c.MOTD},
		{Name: "MEMORY", Value: strings.TrimSuffix(c.Heap, "i")},
		// RCON is reached on the pod IP only; the Service exposes just the game port.
		{Name: "ENABLE_RCON", Value: "true"},
		{Name: "RCON_PASSWORD", ValueFrom: &core.EnvVarSource{SecretKeyRef: &core.SecretKeySelector{
			LocalObjectReference: core.LocalObjectReference{Name: rconSecretName(id)}, Key: "password",
		}}},
	}
	if len(c.Mods) > 0 {
		// itzg pins each project to the given version and removes entries dropped from the list.
		projects := make([]string, 0, len(c.Mods))
		for _, mod := range c.Mods {
			projects = append(projects, mod.ProjectID+":"+mod.VersionID)
		}
		env = append(env, core.EnvVar{Name: "MODRINTH_PROJECTS", Value: strings.Join(projects, ",")})
	}
	for _, setting := range []struct {
		name  string
		value int
	}{
		{"MAX_PLAYERS", c.MaxPlayers}, {"VIEW_DISTANCE", c.ViewDistance},
		{"SIMULATION_DISTANCE", c.SimulationDistance},
	} {
		if setting.value > 0 {
			env = append(env, core.EnvVar{Name: setting.name, Value: strconv.Itoa(setting.value)})
		}
	}
	token := false
	probe := core.ProbeHandler{Exec: &core.ExecAction{Command: []string{"mc-health"}}}
	pod := core.PodSpec{
		AutomountServiceAccountToken: &token,
		Containers: []core.Container{{
			Name: "minecraft", Image: m.image, Env: env,
			Ports: []core.ContainerPort{{Name: "minecraft", ContainerPort: 25565}},
			Resources: core.ResourceRequirements{
				Requests: core.ResourceList{core.ResourceCPU: cpu, core.ResourceMemory: memory},
				Limits:   core.ResourceList{core.ResourceCPU: cpu, core.ResourceMemory: memory},
			},
			ReadinessProbe: &core.Probe{ProbeHandler: probe, PeriodSeconds: 5, TimeoutSeconds: 3},
			VolumeMounts:   []core.VolumeMount{{Name: "world", MountPath: "/data"}},
		}},
		Volumes: []core.Volume{{
			Name: "world", VolumeSource: core.VolumeSource{
				PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: name + "-world"},
			},
		}},
	}
	if c.IconHash != "" {
		// Mount only the icon entry, never the whole settings ConfigMap; itzg copies the file into /data at startup.
		container := &pod.Containers[0]
		container.Env = append(container.Env,
			core.EnvVar{Name: "ICON", Value: iconMountPath + "/server-icon.png"},
			core.EnvVar{Name: "OVERRIDE_ICON", Value: "TRUE"})
		container.VolumeMounts = append(container.VolumeMounts, core.VolumeMount{Name: "icon", MountPath: iconMountPath, ReadOnly: true})
		pod.Volumes = append(pod.Volumes, core.Volume{Name: "icon", VolumeSource: core.VolumeSource{
			ConfigMap: &core.ConfigMapVolumeSource{
				LocalObjectReference: core.LocalObjectReference{Name: settingsName(id)},
				Items:                []core.KeyToPath{{Key: iconKey(c.IconHash), Path: "server-icon.png"}},
			},
		}})
	}
	b, err := json.Marshal(pod)
	if err != nil {
		return nil, err
	}
	revision := fmt.Sprintf("%x", sha256.Sum256(append(b, s.Revision...)))
	controller := true
	revisionHistory := int32(1) // Settings history lives in the ConfigMap; keep the Argo CD tree small.
	owner := meta.OwnerReference{APIVersion: "v1", Kind: "ConfigMap", Name: anchor.Name, UID: anchor.UID, Controller: &controller}
	return &apps.StatefulSet{
		ObjectMeta: meta.ObjectMeta{Name: name, Labels: selector, OwnerReferences: []meta.OwnerReference{owner}},
		Spec: apps.StatefulSetSpec{
			ServiceName: name, Replicas: &replicas, RevisionHistoryLimit: &revisionHistory,
			Selector: &meta.LabelSelector{MatchLabels: selector},
			Template: core.PodTemplateSpec{
				ObjectMeta: meta.ObjectMeta{Labels: selector, Annotations: map[string]string{templateRevision: revision}},
				Spec:       pod,
			},
		},
	}, nil
}

func (m *Manager) status(ctx context.Context, id string, s settings) (Server, error) {
	server := Server{ID: id, Config: s.Config, Pending: s.Pending, Status: Disabled, Error: s.OperationError}
	if s.Edit != nil {
		server.PendingFile = s.Edit.Path
	}
	if s.Deleting {
		server.Status, server.Error = Deleting, s.DeleteBlocker
		return server, nil
	}
	fail := func(message string) (Server, error) {
		server.Status, server.Error = Failed, message
		return server, nil
	}
	if s.RestoreBlocked {
		return fail(s.OperationError)
	}
	if s.Operation != nil {
		server.Status, server.Operation = Maintenance, s.Operation.name()
		return server, nil
	}
	if !s.Enabled {
		return server, nil
	}
	if !m.eula {
		return fail("EULA must be explicitly set to TRUE")
	}

	server.Status = Starting
	set, err := m.client.AppsV1().StatefulSets(m.namespace).Get(ctx, resourceName(id), meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return server, nil
	}
	if err != nil {
		return Server{}, err
	}
	if err := requireOwner(set, id); err != nil {
		return fail(err.Error())
	}
	if set.DeletionTimestamp != nil {
		return server, nil
	}
	if set.Status.ObservedGeneration < set.Generation {
		return server, nil
	}
	if set.Status.ReadyReplicas > 0 && set.Status.CurrentRevision == set.Status.UpdateRevision {
		server.Status = Running
		return server, nil
	}
	pod, err := m.client.CoreV1().Pods(m.namespace).Get(ctx, set.Name+"-0", meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return server, nil
	}
	if err != nil {
		return Server{}, err
	}
	owner := meta.GetControllerOf(pod)
	if owner == nil || owner.Kind != "StatefulSet" || owner.Name != set.Name || owner.UID != set.UID || pod.DeletionTimestamp != nil {
		return server, nil
	}
	if set.Status.UpdateRevision != "" && pod.Labels[apps.StatefulSetRevisionLabel] != set.Status.UpdateRevision {
		return server, nil
	}
	if pod.Status.Phase == core.PodFailed {
		return fail(strings.TrimSpace(pod.Status.Reason + " " + pod.Status.Message))
	}
	for _, container := range pod.Status.ContainerStatuses {
		if waiting := container.State.Waiting; waiting != nil {
			switch waiting.Reason {
			case "CrashLoopBackOff", "ImagePullBackOff", "ErrImagePull", "CreateContainerConfigError":
				return fail(strings.TrimSpace(waiting.Reason + " " + waiting.Message))
			}
		}
	}
	return server, nil
}

func deleteOwned[T meta.Object](ctx context.Context, client resourceClient[T], id, name string) (bool, error) {
	obj, err := client.Get(ctx, name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if err := requireOwner(obj, id); err != nil {
		return false, err
	}
	if obj.GetDeletionTimestamp() != nil {
		return false, nil
	}
	uid, version := obj.GetUID(), obj.GetResourceVersion()
	policy := meta.DeletePropagationForeground
	err = client.Delete(ctx, name, meta.DeleteOptions{
		Preconditions:     &meta.Preconditions{UID: &uid, ResourceVersion: &version},
		PropagationPolicy: &policy,
	})
	if err != nil && !apierrors.IsNotFound(err) {
		return false, err
	}
	_, err = client.Get(ctx, name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return true, nil
	}
	return false, err
}

// remove deletes owned resources in dependency order. Stuck steps and errors are saved in
// settings.DeleteBlocker so status() can report why the server is still present.
func (m *Manager) remove(ctx context.Context, cm *core.ConfigMap, s settings, id string) error {
	blocker, err := m.removeStep(ctx, cm, id)
	if err == nil && blocker == "" {
		return nil
	}
	if err != nil {
		blocker = err.Error()
	}
	if s.DeleteBlocker == blocker {
		return err
	}
	s.DeleteBlocker = blocker
	if saveErr := m.save(ctx, cm, s); saveErr != nil {
		return errors.Join(err, saveErr)
	}
	return err
}

// removeStep returns a waiting reason while a step is pending, and "" once the settings ConfigMap is gone.
func (m *Manager) removeStep(ctx context.Context, cm *core.ConfigMap, id string) (string, error) {
	name := resourceName(id)
	coreClient := m.client.CoreV1()
	gone, err := deleteOwned(ctx, m.client.AppsV1().StatefulSets(m.namespace), id, name)
	if err != nil {
		return "", err
	}
	if !gone {
		return "waiting for StatefulSet " + name + " to be deleted", nil
	}

	// The previous owner may have disappeared during Argo CD recovery.
	// Keep claims until no server pod can still be using them.
	pods, err := coreClient.Pods(m.namespace).List(ctx, meta.ListOptions{LabelSelector: labels.Set(ownership(id)).String()})
	if err != nil {
		return "", err
	}
	if len(pods.Items) > 0 {
		return "waiting for pod " + pods.Items[0].Name + " to stop", nil
	}
	gone, err = deleteOwned(ctx, coreClient.Services(m.namespace), id, name)
	if err != nil {
		return "", err
	}
	if !gone {
		return "waiting for Service " + name + " to be deleted", nil
	}
	for _, suffix := range []string{"-world", "-backup"} {
		gone, err = deleteOwned(ctx, coreClient.PersistentVolumeClaims(m.namespace), id, name+suffix)
		if err != nil {
			return "", err
		}
		if !gone {
			return "waiting for volume " + name + suffix + " to be released", nil
		}
	}
	gone, err = deleteOwned(ctx, coreClient.Secrets(m.namespace), id, rconSecretName(id))
	if err != nil {
		return "", err
	}
	if !gone {
		return "waiting for Secret " + rconSecretName(id) + " to be deleted", nil
	}
	uid := cm.UID
	err = coreClient.ConfigMaps(m.namespace).Delete(ctx, cm.Name, meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &uid}})
	if apierrors.IsNotFound(err) {
		return "", nil
	}
	return "", err
}
