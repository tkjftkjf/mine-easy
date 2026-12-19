package servers

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
)

const editPrefix = "pending-mod-file-"

func editKey(name string) string { return editPrefix + digest(name) }
func sortedPaths(edits map[string]fileEdit) []string {
	var paths []string
	for name := range edits {
		paths = append(paths, name)
	}
	sort.Strings(paths)
	return paths
}

const maxFile = 24 << 10

var configPath = regexp.MustCompile(`^([A-Za-z0-9_][A-Za-z0-9_.-]{0,79}/)?[A-Za-z0-9_][A-Za-z0-9_.-]{0,99}\.(yml|yaml|properties|json|toml|json5)$`)

type ModFile struct {
	Path     string `json:"path"`
	Content  string `json:"content"`
	Revision string `json:"revision"`
}

type fileEdit struct {
	Original string `json:"original"`
	Digest   string `json:"digest"`
}

func digest(data string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(data))) }

func validateFile(f ModFile) error {
	if !configPath.MatchString(f.Path) || len(f.Content) > maxFile || !utf8.ValidString(f.Content) || strings.ContainsRune(f.Content, 0) {
		return fmt.Errorf("%w: unsupported path or text (24 KiB maximum)", ErrInvalid)
	}
	switch path.Ext(f.Path) {
	case ".json":
		if !json.Valid([]byte(f.Content)) {
			return fmt.Errorf("%w: JSON 문법을 확인하세요", ErrInvalid)
		}
	case ".yml", ".yaml":
		var v any
		if err := yaml.Unmarshal([]byte(f.Content), &v); err != nil {
			return fmt.Errorf("%w: YAML 문법을 확인하세요", ErrInvalid)
		}
	}
	return nil
}

func (m *Manager) fileState(ctx context.Context, id string) (*core.ConfigMap, settings, error) {
	cm, s, err := m.load(ctx, id)
	if err != nil {
		return nil, s, err
	}
	if err = s.available(); err != nil {
		return nil, s, err
	}
	if s.Config.Type != "FABRIC" || s.target().Type != "FABRIC" || !s.Started && s.Revision == "" {
		return nil, s, fmt.Errorf("%w: Fabric 서버를 먼저 시작하세요", ErrConflict)
	}
	srv, err := m.status(ctx, id, s)
	if err != nil {
		return nil, s, err
	}
	if srv.Status != Running && srv.Status != Disabled {
		return nil, s, ErrConflict
	}
	return cm, s, nil
}

// Pass filenames as positional arguments. Do not give the reader API credentials.
const readConfigs = `
cd /world
test -d config && test ! -L config || exit 0
cd config
if test -z "$1"; then
  for f in * */*; do
    test ! -L "${f%%/*}" && test ! -L "$f" && test -f "$f" || continue
    printf '%s\n' "$f"
  done
else
  test ! -L "${1%%/*}" && test ! -L "$1" && test -f "$1" && test "$(stat -c %h "./$1")" = 1 || exit 1
  test -r "$1" || exit 1
  printf 'file:'
  head -c 24577 "./$1" | base64
fi
`

func (m *Manager) readConfig(ctx context.Context, id, file string) (string, error) {
	if file != "" && !configPath.MatchString(file) {
		return "", ErrInvalid
	}
	pods := m.client.CoreV1().Pods(m.namespace)
	token := false
	deadline, uid := int64(40), int64(1000)
	pod, err := pods.Create(ctx, &core.Pod{
		ObjectMeta: meta.ObjectMeta{GenerateName: resourceName(id) + "-config-", Labels: map[string]string{idLabel: id}},
		Spec: core.PodSpec{RestartPolicy: core.RestartPolicyNever, ActiveDeadlineSeconds: &deadline, AutomountServiceAccountToken: &token,
			Containers: []core.Container{{Name: "reader", Image: workerImage, Command: []string{"sh", "-ec", readConfigs, "reader", file},
				SecurityContext: &core.SecurityContext{RunAsUser: &uid, RunAsGroup: &uid, AllowPrivilegeEscalation: &token, Capabilities: &core.Capabilities{Drop: []core.Capability{"ALL"}}},
				VolumeMounts:    []core.VolumeMount{{Name: "world", MountPath: "/world", ReadOnly: true}}}},
			Volumes: []core.Volume{{Name: "world", VolumeSource: core.VolumeSource{PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: resourceName(id) + "-world", ReadOnly: true}}}},
		}}, meta.CreateOptions{})
	if err != nil {
		return "", err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = pods.Delete(cleanup, pod.Name, meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &pod.UID}})
	}()
	err = wait.PollUntilContextTimeout(ctx, workerPoll, 45*time.Second, true, func(ctx context.Context) (bool, error) {
		p, err := pods.Get(ctx, pod.Name, meta.GetOptions{})
		if err != nil {
			return false, err
		}
		if p.UID != pod.UID || p.Status.Phase == core.PodFailed {
			return false, ErrConflict
		}
		return p.Status.Phase == core.PodSucceeded, nil
	})
	if err != nil {
		return "", err
	}
	limit := int64(64 << 10)
	out, err := pods.GetLogs(pod.Name, &core.PodLogOptions{Container: "reader", LimitBytes: &limit}).DoRaw(ctx)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func (m *Manager) ModFiles(ctx context.Context, id string) ([]string, error) {
	if _, _, err := m.fileState(ctx, id); err != nil {
		return nil, err
	}
	raw, err := m.readConfig(ctx, id, "")
	if err != nil {
		return nil, err
	}
	files := []string{}
	for _, f := range strings.Split(raw, "\n") {
		if configPath.MatchString(f) {
			files = append(files, f)
		}
	}
	sort.Strings(files)
	return files, nil
}

func (m *Manager) ModFile(ctx context.Context, id, file string) (ModFile, error) {
	if !configPath.MatchString(file) {
		return ModFile{}, ErrInvalid
	}
	cm, s, err := m.fileState(ctx, id)
	if err != nil {
		return ModFile{}, err
	}
	if e, ok := s.Edits[file]; ok {
		return ModFile{file, cm.Data[editKey(file)], e.Digest}, nil
	}
	raw, err := m.readConfig(ctx, id, file)
	if err != nil {
		return ModFile{}, err
	}
	if !strings.HasPrefix(raw, "file:") {
		return ModFile{}, ErrNotFound
	}
	data, err := base64.StdEncoding.DecodeString(raw[5:])
	if err != nil || len(data) > maxFile || !utf8.Valid(data) || strings.ContainsRune(string(data), 0) {
		return ModFile{}, fmt.Errorf("%w: 24 KiB 이하의 UTF-8 텍스트만 지원합니다", ErrInvalid)
	}
	return ModFile{file, string(data), digest(string(data))}, nil
}

func (m *Manager) StageModFile(ctx context.Context, id string, f ModFile) (Server, error) {
	if err := validateFile(f); err != nil {
		return Server{}, err
	}
	current, err := m.ModFile(ctx, id, f.Path)
	if err != nil {
		return Server{}, err
	}
	if current.Revision != f.Revision {
		return Server{}, fmt.Errorf("%w: 파일을 다시 열어 주세요", ErrConflict)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cm, s, err := m.fileState(ctx, id)
	if err != nil {
		return Server{}, err
	}
	original := current.Revision
	if e, ok := s.Edits[f.Path]; ok {
		if e.Digest != f.Revision {
			return Server{}, fmt.Errorf("%w: 파일을 다시 열어 주세요", ErrConflict)
		}
		original = e.Original
	}
	if f.Content == current.Content {
		return m.status(ctx, id, s)
	}
	c := s.target()
	if digest(f.Content) == original {
		delete(s.Edits, f.Path)
	} else {
		if s.Edits == nil {
			s.Edits = make(map[string]fileEdit)
		}
		s.Edits[f.Path] = fileEdit{Original: original, Digest: digest(f.Content)}
		cm.Data[editKey(f.Path)] = f.Content
	}
	s.stage(c)
	if err = m.save(ctx, cm, s); err != nil {
		return Server{}, err
	}
	return m.status(ctx, id, s)
}
