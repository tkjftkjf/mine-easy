package main

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/util/retry"
)

const (
	namespace  = "mine-easy-poc"
	parentName = "mine-easy-servers"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("mine-easy-poc", flag.ContinueOnError)
	kubeconfig := flags.String("kubeconfig", "", "path to the PoC cluster kubeconfig (required)")
	clusterContext := flags.String("context", "k3d-mine-easy", "kubeconfig context")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "Usage: mine-easy-poc --kubeconfig PATH [--context NAME] reconcile | {start|stop} {alpha|beta}")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	maps := []string{"alpha", "beta"}
	var enabled string
	switch {
	case flags.NArg() == 1 && flags.Arg(0) == "reconcile":
	case flags.NArg() == 2 && (flags.Arg(0) == "start" || flags.Arg(0) == "stop") &&
		(flags.Arg(1) == "alpha" || flags.Arg(1) == "beta"):
		maps = []string{flags.Arg(1)}
		enabled = "true"
		if flags.Arg(0) == "stop" {
			enabled = "false"
		}
	default:
		flags.Usage()
		return errors.New("invalid command")
	}
	if *kubeconfig == "" || *clusterContext == "" {
		return errors.New("--kubeconfig and a non-empty context are required")
	}
	config, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
		&clientcmd.ClientConfigLoadingRules{ExplicitPath: *kubeconfig},
		&clientcmd.ConfigOverrides{CurrentContext: *clusterContext},
	).ClientConfig()
	if err != nil {
		return err
	}
	if *clusterContext != "k3d-mine-easy" || config.Host != "https://127.0.0.1:16443" {
		return errors.New("PoC requires the dedicated local k3d-mine-easy cluster")
	}
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		return err
	}
	parent, err := client.CoreV1().ConfigMaps(namespace).Get(ctx, parentName, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("look up Helm parent %s/%s: %w", namespace, parentName, err)
	}
	if parent.UID == "" || parent.DeletionTimestamp != nil {
		return fmt.Errorf("Helm parent %s/%s must exist and be active", namespace, parentName)
	}

	var failures []error
	for _, name := range maps {
		if err := reconcile(ctx, client, parent, name, enabled); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", name, err))
		}
	}
	return errors.Join(failures...)
}

func reconcile(ctx context.Context, client kubernetes.Interface, parent *corev1.ConfigMap, name, enabled string) error {
	settings, err := reconcileSettings(ctx, client, name, enabled)
	if err != nil {
		return fmt.Errorf("reconcile settings: %w", err)
	}
	var replicas int32
	switch settings.Data["enabled"] {
	case "true":
		replicas = 1
	case "false":
	default:
		return fmt.Errorf("invalid enabled value %q in ConfigMap %s", settings.Data["enabled"], settings.Name)
	}

	labels := map[string]string{"mine-easy-poc/map": name}
	owner := metav1.OwnerReference{APIVersion: "v1", Kind: "ConfigMap", Name: parent.Name, UID: parent.UID}
	for _, purpose := range []string{"world", "backup"} {
		size := "64Mi"
		if purpose == "world" {
			size = "1Gi"
		}
		claim := &corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: name + "-" + purpose, Labels: labels},
			Spec: corev1.PersistentVolumeClaimSpec{
				AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
				Resources: corev1.VolumeResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse(size)},
				},
			},
		}
		if _, err := client.CoreV1().PersistentVolumeClaims(namespace).Create(ctx, claim, metav1.CreateOptions{}); err != nil && !apierrors.IsAlreadyExists(err) {
			return fmt.Errorf("ensure PVC %s: %w", claim.Name, err)
		}
	}

	service := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels},
		Spec: corev1.ServiceSpec{
			ClusterIP: corev1.ClusterIPNone,
			Selector:  labels,
			Ports:     []corev1.ServicePort{{Name: "game", Port: 25565}},
		},
	}
	if _, err := client.CoreV1().Services(namespace).Create(ctx, service, metav1.CreateOptions{}); err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("ensure governing Service: %w", err)
	}

	sets := client.AppsV1().StatefulSets(namespace)
	err = retry.OnError(retry.DefaultRetry, retryableWrite, func() error {
		current, err := sets.Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			_, err = sets.Create(ctx, statefulSet(name, labels, replicas, owner), metav1.CreateOptions{})
			return err
		}
		if err != nil {
			return err
		}
		if current.DeletionTimestamp != nil {
			return fmt.Errorf("StatefulSet %s is being deleted; retry after deletion", name)
		}
		if current.Spec.Replicas != nil && *current.Spec.Replicas == replicas &&
			len(current.OwnerReferences) == 1 && current.OwnerReferences[0].UID == owner.UID {
			return nil
		}
		current.Spec.Replicas = &replicas
		current.OwnerReferences = []metav1.OwnerReference{owner}
		_, err = sets.Update(ctx, current, metav1.UpdateOptions{})
		return err
	})
	if err != nil {
		return fmt.Errorf("reconcile StatefulSet: %w", err)
	}
	fmt.Printf("%s replicas=%d ownerUID=%s settings=%s\n", name, replicas, owner.UID, settings.Data["marker"])
	return nil
}

func retryableWrite(err error) bool {
	return apierrors.IsConflict(err) || apierrors.IsAlreadyExists(err)
}

func reconcileSettings(ctx context.Context, client kubernetes.Interface, name, enabled string) (*corev1.ConfigMap, error) {
	maps := client.CoreV1().ConfigMaps(namespace)
	settingsName := name + "-settings"
	var settings *corev1.ConfigMap
	err := retry.OnError(retry.DefaultRetry, retryableWrite, func() error {
		var err error
		settings, err = maps.Get(ctx, settingsName, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			initialEnabled := enabled
			if initialEnabled == "" {
				initialEnabled = "true"
			}
			settings, err = maps.Create(ctx, &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{Name: settingsName},
				Data:       map[string]string{"enabled": initialEnabled, "marker": name + "-settings-" + rand.Text()},
			}, metav1.CreateOptions{})
			return err
		}
		if err != nil {
			return err
		}
		if enabled == "" || settings.Data["enabled"] == enabled {
			return nil
		}
		if settings.Data == nil {
			settings.Data = make(map[string]string)
		}
		settings.Data["enabled"] = enabled
		settings, err = maps.Update(ctx, settings, metav1.UpdateOptions{})
		return err
	})
	return settings, err
}

func statefulSet(name string, labels map[string]string, replicas int32, owner metav1.OwnerReference) *appsv1.StatefulSet {
	mountToken := false
	pod := corev1.PodSpec{
		AutomountServiceAccountToken: &mountToken,
		Containers: []corev1.Container{{
			Name:    "map",
			Image:   "busybox:1.37.0",
			Command: []string{"sh", "-ec", markerScript},
			Env: []corev1.EnvVar{
				{Name: "MAP_NAME", Value: name},
				{Name: "POD_UID", ValueFrom: &corev1.EnvVarSource{
					FieldRef: &corev1.ObjectFieldSelector{FieldPath: "metadata.uid"},
				}},
			},
			VolumeMounts: []corev1.VolumeMount{{Name: "settings", MountPath: "/settings", ReadOnly: true}},
		}},
		Volumes: []corev1.Volume{{
			Name: "settings",
			VolumeSource: corev1.VolumeSource{
				ConfigMap: &corev1.ConfigMapVolumeSource{
					LocalObjectReference: corev1.LocalObjectReference{Name: name + "-settings"},
				},
			},
		}},
	}
	for _, purpose := range []string{"world", "backup"} {
		pod.Volumes = append(pod.Volumes, corev1.Volume{
			Name: purpose,
			VolumeSource: corev1.VolumeSource{
				PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: name + "-" + purpose},
			},
		})
		pod.Containers[0].VolumeMounts = append(pod.Containers[0].VolumeMounts,
			corev1.VolumeMount{Name: purpose, MountPath: "/" + purpose})
	}
	return &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels, OwnerReferences: []metav1.OwnerReference{owner}},
		Spec: appsv1.StatefulSetSpec{
			ServiceName: name,
			Replicas:    &replicas,
			Selector:    &metav1.LabelSelector{MatchLabels: labels},
			Template:    corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: labels}, Spec: pod},
		},
	}
}

const markerScript = `
for purpose in world backup; do
	marker="/$purpose/marker"
	if [ ! -f "$marker" ]; then
		tmp=$(mktemp "/$purpose/.marker.XXXXXX")
		printf '%s-%s-%s\n' "$MAP_NAME" "$purpose" "$POD_UID" > "$tmp"
		ln "$tmp" "$marker" || test -f "$marker"
		rm "$tmp"
	fi
done
printf 'map=%s settings=%s world=%s backup=%s\n' \
	"$MAP_NAME" "$(cat /settings/marker)" "$(cat /world/marker)" "$(cat /backup/marker)"
trap 'exit 0' TERM
sleep 2147483647 &
wait
`
