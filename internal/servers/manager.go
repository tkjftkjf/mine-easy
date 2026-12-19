package servers

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"strings"
	"sync"

	"github.com/tkjftkjf/mine-easy/internal/rcon"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
)

const (
	idLabel         = "mine-easy.io/server-id"
	managedLabel    = "app.kubernetes.io/managed-by"
	managedBy       = "mine-easy"
	anchorName      = "mine-easy-servers"
	routeAnnotation = "mc-router.itzg.me/externalServerName"
)

var modIdentifier = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

var (
	ErrInvalid  = errors.New("invalid server request")
	ErrConflict = errors.New("server conflict")
	ErrNotFound = errors.New("server not found")
)

type Manager struct {
	client        kubernetes.Interface
	namespace     string
	baseDomain    string
	image         string
	eula          bool
	storageClass  string
	backupStorage string
	dialRCON      func(ctx context.Context, addr, password string) (rconClient, error)
	rconAddress   func(podIP string) string
	mu            sync.Mutex
	workers       map[string]bool
}

type settings struct {
	Edits          map[string]fileEdit `json:"modFiles,omitempty"`
	Config         Config              `json:"config"`
	Pending        *Config             `json:"pending,omitempty"`
	Enabled        bool                `json:"enabled"`
	Deleting       bool                `json:"deleting,omitempty"`
	Revision       string              `json:"revision,omitempty"`
	Started        bool                `json:"started,omitempty"`
	Backups        []backupRecord      `json:"backups,omitempty"`
	Operation      *backupOperation    `json:"backupOperation,omitempty"`
	OperationError string              `json:"operationError,omitempty"`
	DeleteBlocker  string              `json:"deleteBlocker,omitempty"`
	RestoreBlocked bool                `json:"restoreBlocked,omitempty"`
	LastDaily      string              `json:"lastDailyBackup,omitempty"`
	Players        Players             `json:"players"`
	// PlayersSync is the pod and players state last applied over RCON; AppliedOps are the ops granted then.
	PlayersSync  string   `json:"playersSync,omitempty"`
	AppliedOps   []string `json:"appliedOps,omitempty"`
	PlayersError string   `json:"playersError,omitempty"`
}

func New(client kubernetes.Interface, namespace string) *Manager {
	if namespace == "" {
		namespace = "default"
	}
	return &Manager{
		client: client, namespace: namespace,
		baseDomain:    strings.TrimSuffix(os.Getenv("BASE_DOMAIN"), "."),
		image:         envDefault("MINECRAFT_IMAGE", "itzg/minecraft-server:java25"),
		eula:          os.Getenv("EULA") == "TRUE",
		storageClass:  os.Getenv("STORAGE_CLASS"),
		backupStorage: envDefault("BACKUP_STORAGE", "10Gi"),
		workers:       make(map[string]bool),
		dialRCON:      dialRCON,
	}
}

func dialRCON(ctx context.Context, addr, password string) (rconClient, error) {
	conn, err := rcon.Dial(ctx, addr, password)
	if err != nil {
		return nil, err
	}
	return conn, nil
}

func envDefault(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func (m *Manager) validate(c *Config) error {
	if strings.TrimSpace(c.Name) == "" || len(validation.IsDNS1123Label(c.Subdomain)) != 0 ||
		m.baseDomain == "" || len(validation.IsDNS1123Subdomain(m.hostname(*c))) != 0 {
		return fmt.Errorf("%w: name and valid subdomain under BASE_DOMAIN are required", ErrInvalid)
	}
	if c.Type != "VANILLA" && c.Type != "FABRIC" || strings.TrimSpace(c.Version) == "" {
		return fmt.Errorf("%w: type must be VANILLA or FABRIC and version is required", ErrInvalid)
	}
	if c.CPU == "" {
		c.CPU = "1"
	}
	if c.Heap == "" {
		c.Heap = "2G"
	}
	if c.Storage == "" {
		c.Storage = "10Gi"
	}
	for _, value := range []string{c.CPU, c.Storage, m.backupStorage} {
		q, err := resource.ParseQuantity(value)
		if err != nil || q.Sign() <= 0 {
			return fmt.Errorf("%w: invalid quantity %q", ErrInvalid, value)
		}
	}
	if _, err := heapMemory(c.Heap); err != nil {
		return err
	}
	if len(c.Mods) > 0 && c.Type != "FABRIC" {
		return fmt.Errorf("%w: mods require the FABRIC server type", ErrInvalid)
	}
	seen := make(map[string]bool, len(c.Mods))
	for _, mod := range c.Mods {
		if !modIdentifier.MatchString(mod.ProjectID) || !modIdentifier.MatchString(mod.VersionID) || seen[mod.ProjectID] {
			return fmt.Errorf("%w: invalid or duplicate mod %q", ErrInvalid, mod.ProjectID)
		}
		seen[mod.ProjectID] = true
	}
	if len(c.Mods) == 0 {
		c.Mods = nil
	}
	if c.MaxPlayers < 0 || c.ViewDistance < 0 || c.SimulationDistance < 0 || c.SpawnProtection < 0 {
		return fmt.Errorf("%w: game distances and player counts must be nonnegative", ErrInvalid)
	}
	return nil
}

func resourceName(id string) string         { return "mine-" + id }
func settingsName(id string) string         { return resourceName(id) + "-settings" }
func (m *Manager) hostname(c Config) string { return c.Subdomain + "." + m.baseDomain }
func ownership(id string) map[string]string {
	return map[string]string{managedLabel: managedBy, idLabel: id}
}

func owns(obj meta.Object, id string) bool {
	l := obj.GetLabels()
	return id != "" && l[managedLabel] == managedBy && l[idLabel] == id
}

func requireOwner(obj meta.Object, id string) error {
	if !owns(obj, id) {
		return fmt.Errorf("%w: resource %s is not owned by server %s", ErrConflict, obj.GetName(), id)
	}
	return nil
}

func decode(cm *core.ConfigMap) (settings, error) {
	var s settings
	if err := json.Unmarshal([]byte(cm.Data["settings.json"]), &s); err != nil {
		return s, fmt.Errorf("read %s: %w", cm.Name, err)
	}
	return s, nil
}

// target is the config the next restart runs: the pending config if one is staged, otherwise the applied one.
func (s settings) target() Config {
	if s.Pending != nil {
		return *s.Pending
	}
	return s.Config
}

// stage applies c directly to an unstarted server. A started server keeps running its config and queues c as Pending.
func (s *settings) stage(c Config) {
	if s.Enabled || s.Started || s.Revision != "" {
		s.Config.Subdomain = c.Subdomain
		s.Config.Name = c.Name
		s.Pending = nil
		if len(s.Edits) > 0 || !reflect.DeepEqual(s.Config, c) {
			s.Pending = &c
		}
	} else {
		s.Config, s.Pending = c, nil
	}
}

func (m *Manager) save(ctx context.Context, cm *core.ConfigMap, s settings) error {
	pruneIcons(cm, s)
	keep := make(map[string]bool, len(s.Edits))
	for name := range s.Edits {
		keep[editKey(name)] = true
	}
	for key := range cm.Data {
		if strings.HasPrefix(key, editPrefix) && !keep[key] {
			delete(cm.Data, key)
		}
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if cm.Data == nil {
		cm.Data = make(map[string]string)
	}
	cm.Data["settings.json"] = string(b)
	maps := m.client.CoreV1().ConfigMaps(m.namespace)
	updated, err := maps.Update(ctx, cm, meta.UpdateOptions{})
	if err != nil {
		return err
	}
	*cm = *updated // Later writes in the same call need the new resourceVersion.
	return nil
}

func (m *Manager) records(ctx context.Context) ([]core.ConfigMap, error) {
	list, err := m.client.CoreV1().ConfigMaps(m.namespace).List(ctx, meta.ListOptions{
		LabelSelector: labels.Set{managedLabel: managedBy}.String(),
	})
	if err != nil {
		return nil, err
	}
	records := make([]core.ConfigMap, 0, len(list.Items))
	for _, cm := range list.Items {
		id := cm.Labels[idLabel]
		if owns(&cm, id) && cm.Name == settingsName(id) {
			records = append(records, cm)
		}
	}
	return records, nil
}

func (m *Manager) load(ctx context.Context, id string) (*core.ConfigMap, settings, error) {
	if id == "" || len(validation.IsDNS1123Label(resourceName(id))) != 0 {
		return nil, settings{}, ErrNotFound
	}
	cm, err := m.client.CoreV1().ConfigMaps(m.namespace).Get(ctx, settingsName(id), meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, settings{}, ErrNotFound
	}
	if err != nil {
		return nil, settings{}, err
	}
	if err := requireOwner(cm, id); err != nil {
		return nil, settings{}, err
	}
	s, err := decode(cm)
	return cm, s, err
}

func (m *Manager) checkRoute(ctx context.Context, id string, c Config) error {
	records, err := m.records(ctx)
	if err != nil {
		return err
	}
	for _, cm := range records {
		if owns(&cm, id) {
			continue
		}
		s, err := decode(&cm)
		if err != nil {
			return err
		}
		if s.Config.Subdomain == c.Subdomain {
			return fmt.Errorf("%w: subdomain %q is already in use", ErrConflict, c.Subdomain)
		}
	}
	services, err := m.client.CoreV1().Services(m.namespace).List(ctx, meta.ListOptions{})
	if err != nil {
		return err
	}
	for _, svc := range services.Items {
		if svc.Name == resourceName(id) && owns(&svc, id) {
			continue
		}
		for _, host := range strings.Split(svc.Annotations[routeAnnotation], ",") {
			if strings.EqualFold(strings.TrimSuffix(strings.TrimSpace(host), "."), m.hostname(c)) {
				return fmt.Errorf("%w: hostname %q is already routed", ErrConflict, m.hostname(c))
			}
		}
	}
	return nil
}

func (m *Manager) List(ctx context.Context) ([]Server, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	records, err := m.records(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]Server, 0, len(records))
	for _, cm := range records {
		s, err := decode(&cm)
		if err != nil {
			return nil, err
		}
		server, err := m.status(ctx, cm.Labels[idLabel], s)
		if err != nil {
			return nil, err
		}
		result = append(result, server)
	}
	return result, nil
}

func (m *Manager) Get(ctx context.Context, id string) (Server, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, s, err := m.load(ctx, id)
	if err != nil {
		return Server{}, err
	}
	return m.status(ctx, id, s)
}

func (m *Manager) Create(ctx context.Context, c Config) (Server, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.validate(&c); err != nil {
		return Server{}, err
	}
	id := strings.ToLower(rand.Text())
	if err := m.checkRoute(ctx, id, c); err != nil {
		return Server{}, err
	}
	c.IconHash = "" // Icons are set through SetIcon; a client-supplied hash would reference a missing entry.
	s := settings{Config: c}
	b, err := json.Marshal(s)
	if err != nil {
		return Server{}, err
	}
	cm := &core.ConfigMap{
		ObjectMeta: meta.ObjectMeta{Name: settingsName(id), Labels: ownership(id)},
		Data:       map[string]string{"settings.json": string(b)},
	}
	if _, err := m.client.CoreV1().ConfigMaps(m.namespace).Create(ctx, cm, meta.CreateOptions{}); err != nil {
		return Server{}, err
	}
	return m.apply(ctx, id, s)
}

func (m *Manager) Update(ctx context.Context, id string, c Config) (Server, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cm, s, err := m.load(ctx, id)
	if err != nil {
		return Server{}, err
	}
	if err := s.available(); err != nil {
		return Server{}, err
	}
	server, err := m.status(ctx, id, s)
	if err != nil {
		return Server{}, err
	}
	if server.Status == Failed {
		return Server{}, fmt.Errorf("%w: %s", ErrConflict, server.Error)
	}
	if err := m.validate(&c); err != nil {
		return Server{}, err
	}
	currentStorage, err := resource.ParseQuantity(s.Config.Storage)
	if err != nil {
		return Server{}, fmt.Errorf("read current storage: %w", err)
	}
	if currentStorage.Cmp(resource.MustParse(c.Storage)) > 0 {
		return Server{}, fmt.Errorf("%w: storage cannot be reduced", ErrInvalid)
	}
	if err := m.checkRoute(ctx, id, c); err != nil {
		return Server{}, err
	}
	c.IconHash = s.target().IconHash // The icon changes only through SetIcon and DeleteIcon.
	if len(s.Edits) > 0 && c.Type != "FABRIC" {
		return Server{}, ErrConflict
	}
	s.stage(c)
	if err := m.save(ctx, cm, s); err != nil {
		return Server{}, err
	}
	return m.apply(ctx, id, s)
}

func (m *Manager) Action(ctx context.Context, id, action string) (Server, error) {
	m.mu.Lock()
	locked := true
	defer func() {
		if locked {
			m.mu.Unlock()
		}
	}()
	cm, s, err := m.load(ctx, id)
	if err != nil {
		return Server{}, err
	}
	if err := s.available(); err != nil {
		return Server{}, err
	}
	switch action {
	case "stop":
		s.Enabled = false
	case "cancel":
		s.Edits = nil
		s.Pending = nil
	case "start", "restart":
		if s.RestoreBlocked {
			return Server{}, fmt.Errorf("%w: a successful restore is required", ErrConflict)
		}
		if !m.eula {
			return Server{}, fmt.Errorf("%w: EULA must be explicitly set to TRUE", ErrInvalid)
		}
		if action == "restart" && !s.Enabled {
			return Server{}, fmt.Errorf("%w: disabled server must be started first", ErrConflict)
		}
		if action == "restart" || !s.Enabled {
			if s.Pending != nil {
				op := newBackupOperation("backup", "", true)
				op.ApplyPending = true
				op.Edits = s.Edits
				if err := m.beginOperation(ctx, cm, id, s, op); err != nil {
					return Server{}, err
				}
				m.mu.Unlock()
				locked = false
				if err := m.runOperation(ctx, id, op); err != nil {
					return Server{}, err
				}
				return m.Get(ctx, id)
			}
			s.Revision = rand.Text()
		}
		s.Enabled, s.Started = true, true
	default:
		return Server{}, fmt.Errorf("%w: unknown action %q", ErrInvalid, action)
	}
	if err := m.save(ctx, cm, s); err != nil {
		return Server{}, err
	}
	return m.apply(ctx, id, s)
}

func (m *Manager) Delete(ctx context.Context, id, confirmation string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cm, s, err := m.load(ctx, id)
	if err != nil {
		return err
	}
	if s.Operation != nil {
		return fmt.Errorf("%w: maintenance in progress", ErrConflict)
	}
	if confirmation != s.Config.Name {
		return fmt.Errorf("%w: server name does not match", ErrInvalid)
	}
	if !s.Deleting {
		s.Deleting, s.Enabled = true, false
		if err := m.save(ctx, cm, s); err != nil {
			return err
		}
	}
	return m.remove(ctx, cm, s, id)
}

func (m *Manager) Reconcile(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	records, err := m.records(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for i := range records {
		cm := &records[i]
		id := cm.Labels[idLabel]
		s, err := decode(cm)
		if err == nil {
			if s.Deleting {
				err = m.remove(ctx, cm, s, id)
			} else if s.Operation != nil {
				m.resumeOperation(ctx, id, *s.Operation)
			} else {
				err = m.sync(ctx, id, s)
				if err == nil {
					err = m.reconcilePlayers(ctx, cm, id, &s)
				}
				if err == nil {
					err = m.scheduleBackup(ctx, cm, id, s)
				}
			}
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", id, err))
		}
	}
	return errors.Join(failures...)
}

func (m *Manager) apply(ctx context.Context, id string, s settings) (Server, error) {
	if err := m.sync(ctx, id, s); err != nil {
		return Server{ID: id, Config: s.Config, Pending: s.Pending, Status: Failed, Error: err.Error()}, err
	}
	return m.status(ctx, id, s)
}
