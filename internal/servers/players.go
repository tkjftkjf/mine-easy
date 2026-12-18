package servers

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strings"
	"time"

	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Players is the desired whitelist and operator state. It lives in settings rather than Config,
// so editing it never changes the pod template and never waits for a restart.
type Players struct {
	WhitelistEnabled bool     `json:"whitelistEnabled"`
	Whitelist        []string `json:"whitelist"`
	Ops              []string `json:"ops"`
}

// PlayersStatus is the players API response. Applied means the running pod already has the desired state.
type PlayersStatus struct {
	Players
	Applied bool   `json:"applied"`
	Error   string `json:"error,omitempty"`
}

// rconClient is the part of internal/rcon.Conn the manager uses; tests replace it with a fake.
type rconClient interface {
	Execute(ctx context.Context, command string) (string, error)
	Close() error
}

const (
	rconPort         = "25575"
	rconTimeout      = 30 * time.Second
	maxPlayerEntries = 200
)

var playerName = regexp.MustCompile(`^[A-Za-z0-9_]{3,16}$`)

func rconSecretName(id string) string { return resourceName(id) + "-rcon" }

func normalizePlayers(p *Players) error {
	var err error
	if p.Whitelist, err = uniqueNames("whitelist", p.Whitelist); err != nil {
		return err
	}
	p.Ops, err = uniqueNames("ops", p.Ops)
	return err
}

// uniqueNames validates Minecraft usernames and drops case-insensitive duplicates, keeping the first spelling.
func uniqueNames(field string, names []string) ([]string, error) {
	if len(names) > maxPlayerEntries {
		return nil, fmt.Errorf("%w: %s has more than %d entries", ErrInvalid, field, maxPlayerEntries)
	}
	out := make([]string, 0, len(names))
	for _, name := range names {
		if !playerName.MatchString(name) {
			return nil, fmt.Errorf("%w: %q is not a Minecraft username", ErrInvalid, name)
		}
		if !hasName(out, name) {
			out = append(out, name)
		}
	}
	return out, nil
}

func hasName(names []string, name string) bool {
	return slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, name) })
}

// parseWhitelist reads the names after the colon in "There are 2 whitelisted players: a, b".
func parseWhitelist(reply string) []string {
	_, list, found := strings.Cut(reply, ":")
	if !found {
		return nil
	}
	var names []string
	for _, name := range strings.Split(list, ",") {
		if name = strings.TrimSpace(name); name != "" {
			names = append(names, name)
		}
	}
	return names
}

// runningPod returns the server's pod while the server is Running, and nil otherwise.
func (m *Manager) runningPod(ctx context.Context, id string, s settings) (*core.Pod, error) {
	server, err := m.status(ctx, id, s)
	if err != nil || server.Status != Running {
		return nil, err
	}
	return m.client.CoreV1().Pods(m.namespace).Get(ctx, resourceName(id)+"-0", meta.GetOptions{})
}

// playersKey identifies one pod with one desired state; a new pod or a changed list means a new sync.
func playersKey(pod *core.Pod, p Players) string {
	b, _ := json.Marshal(p) // Strings and bools always marshal.
	return fmt.Sprintf("%s/%x", pod.UID, sha256.Sum256(b))
}

// applyPlayers pushes the desired state to a running server once per pod and state.
// Failures are stored in settings.PlayersError so the server keeps running; the caller saves settings.
func (m *Manager) applyPlayers(ctx context.Context, id string, s *settings) {
	pod, err := m.runningPod(ctx, id, *s)
	if err != nil {
		s.PlayersError = err.Error()
		return
	}
	if pod == nil {
		// Stopped: nothing to push. The next start has a new pod UID, which triggers a sync.
		s.PlayersError = ""
		return
	}
	key := playersKey(pod, s.Players)
	if key == s.PlayersSync {
		// Already applied to this pod, so an error recorded before that sync is stale.
		s.PlayersError = ""
		return
	}
	if err := m.pushPlayers(ctx, pod, id, *s); err != nil {
		s.PlayersError = err.Error()
		return
	}
	s.PlayersSync, s.PlayersError = key, ""
	s.AppliedOps = slices.Clone(s.Players.Ops)
}

// pushPlayers runs whitelist and op commands over RCON. Reply text is not checked: unknown names are
// not reported as errors.
// shortcut: a name the server rejects reads as applied until the next change; check whitelist list to verify.
func (m *Manager) pushPlayers(ctx context.Context, pod *core.Pod, id string, s settings) error {
	secret, err := m.client.CoreV1().Secrets(m.namespace).Get(ctx, rconSecretName(id), meta.GetOptions{})
	if err != nil {
		return fmt.Errorf("read RCON secret: %w", err)
	}
	if err := requireOwner(secret, id); err != nil {
		return err
	}
	if pod.Status.PodIP == "" {
		return fmt.Errorf("pod %s has no IP yet", pod.Name)
	}
	ctx, cancel := context.WithTimeout(ctx, rconTimeout)
	defer cancel()
	addr := net.JoinHostPort(pod.Status.PodIP, rconPort)
	if m.rconAddress != nil {
		addr = m.rconAddress(pod.Status.PodIP)
	}
	conn, err := m.dialRCON(ctx, addr, string(secret.Data["password"]))
	if err != nil {
		return fmt.Errorf("connect RCON: %w", err)
	}
	defer conn.Close()

	p := s.Players
	toggle := "off"
	if p.WhitelistEnabled {
		toggle = "on"
	}
	var commands []string
	exec := func(command string) (string, error) {
		reply, err := conn.Execute(ctx, command)
		if err != nil {
			return "", fmt.Errorf("%s: %w", command, err)
		}
		return reply, nil
	}
	if _, err := exec("whitelist " + toggle); err != nil {
		return err
	}
	reply, err := exec("whitelist list")
	if err != nil {
		return err
	}
	current := parseWhitelist(reply)
	for _, name := range p.Whitelist {
		if !hasName(current, name) {
			commands = append(commands, "whitelist add "+name)
		}
	}
	for _, name := range current {
		if !hasName(p.Whitelist, name) {
			commands = append(commands, "whitelist remove "+name)
		}
	}
	for _, name := range p.Ops {
		commands = append(commands, "op "+name)
	}
	// There is no reliable operator list, so deop the names this manager granted before.
	for _, name := range s.AppliedOps {
		if !hasName(p.Ops, name) {
			commands = append(commands, "deop "+name)
		}
	}
	for _, command := range commands {
		if _, err := exec(command); err != nil {
			return err
		}
	}
	return nil
}

// reconcilePlayers syncs a running server and saves settings only when the sync state changed.
func (m *Manager) reconcilePlayers(ctx context.Context, cm *core.ConfigMap, id string, s *settings) error {
	before := *s
	m.applyPlayers(ctx, id, s)
	if s.PlayersSync == before.PlayersSync && s.PlayersError == before.PlayersError {
		return nil
	}
	return m.save(ctx, cm, *s)
}

// SetRCONAddress maps a pod IP to the address RCON dials. Callers outside the cluster use it with a port-forward.
func (m *Manager) SetRCONAddress(address func(podIP string) string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rconAddress = address
}

// Players returns the desired state and whether the running server has it.
func (m *Manager) Players(ctx context.Context, id string) (PlayersStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, s, err := m.load(ctx, id)
	if err != nil {
		return PlayersStatus{}, err
	}
	return m.playersStatus(ctx, id, s)
}

// SetPlayers stores the desired state and applies it at once when the server is running.
// Stopped servers keep the state and apply it at the next start.
func (m *Manager) SetPlayers(ctx context.Context, id string, p Players) (PlayersStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cm, s, err := m.load(ctx, id)
	if err != nil {
		return PlayersStatus{}, err
	}
	if err := s.available(); err != nil {
		return PlayersStatus{}, err
	}
	if err := normalizePlayers(&p); err != nil {
		return PlayersStatus{}, err
	}
	s.Players = p
	m.applyPlayers(ctx, id, &s)
	if err := m.save(ctx, cm, s); err != nil {
		return PlayersStatus{}, err
	}
	return m.playersStatus(ctx, id, s)
}

func (m *Manager) playersStatus(ctx context.Context, id string, s settings) (PlayersStatus, error) {
	pod, err := m.runningPod(ctx, id, s)
	if err != nil {
		return PlayersStatus{}, err
	}
	p := s.Players
	if p.Whitelist == nil {
		p.Whitelist = []string{}
	}
	if p.Ops == nil {
		p.Ops = []string{}
	}
	applied := pod != nil && playersKey(pod, s.Players) == s.PlayersSync
	return PlayersStatus{Players: p, Applied: applied, Error: s.PlayersError}, nil
}
