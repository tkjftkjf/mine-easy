package servers

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	core "k8s.io/api/core/v1"
)

type Backup struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"createdAt"`
	Automatic bool      `json:"automatic"`
}

type backupRecord struct {
	Backup
	Config Config `json:"config"`
}

type backupOperation struct {
	Edits        map[string]fileEdit `json:"modFiles,omitempty"`
	ID           string              `json:"id"`
	Kind         string              `json:"kind"`
	Backup       Backup              `json:"backup"`
	ApplyPending bool                `json:"applyPending,omitempty"`
	Result       *string             `json:"result,omitempty"`
}

// name is the public operation name shown while the operation runs.
func (op backupOperation) name() string {
	if op.Kind == "backup" && op.ApplyPending {
		return "apply"
	}
	return op.Kind
}

func newBackupOperation(kind, backupID string, automatic bool) backupOperation {
	id := strings.ToLower(rand.Text())
	if backupID == "" {
		backupID = id
	}
	return backupOperation{ID: id, Kind: kind, Backup: Backup{
		ID: backupID, CreatedAt: time.Now().UTC(), Automatic: automatic,
	}}
}

func (s settings) available() error {
	if s.Deleting {
		return fmt.Errorf("%w: server is being deleted", ErrConflict)
	}
	if s.Operation != nil {
		return fmt.Errorf("%w: server maintenance in progress", ErrConflict)
	}
	return nil
}

func (m *Manager) Backup(ctx context.Context, id string) (Backup, error) {
	op := newBackupOperation("backup", "", false)
	if err := m.requestOperation(ctx, id, op); err != nil {
		return Backup{}, err
	}
	return op.Backup, nil
}

func (m *Manager) Backups(ctx context.Context, id string) ([]Backup, error) {
	_, s, err := m.load(ctx, id)
	if err != nil {
		return nil, err
	}
	result := make([]Backup, 0, len(s.Backups))
	for _, record := range s.Backups {
		result = append(result, record.Backup)
	}
	sort.SliceStable(result, func(i, j int) bool { return result[i].CreatedAt.After(result[j].CreatedAt) })
	return result, nil
}

func (m *Manager) Restore(ctx context.Context, id, backupID string) error {
	if !validOperationID.MatchString(backupID) {
		return ErrNotFound
	}
	return m.requestOperation(ctx, id, newBackupOperation("restore", backupID, false))
}

func (m *Manager) DeleteBackup(ctx context.Context, id, backupID string) error {
	if !validOperationID.MatchString(backupID) {
		return ErrNotFound
	}
	return m.requestOperation(ctx, id, newBackupOperation("delete", backupID, false))
}

func (m *Manager) requestOperation(ctx context.Context, id string, op backupOperation) error {
	m.mu.Lock()
	cm, s, err := m.load(ctx, id)
	if err == nil {
		err = m.beginOperation(ctx, cm, id, s, op)
	}
	m.mu.Unlock()
	if err != nil {
		return err
	}
	return m.runOperation(ctx, id, op)
}

func (m *Manager) beginOperation(ctx context.Context, cm *core.ConfigMap, id string, s settings, op backupOperation) error {
	if err := s.available(); err != nil {
		return err
	}
	if op.Kind != "backup" {
		if s.backupIndex(op.Backup.ID) < 0 {
			return ErrNotFound
		}
	} else if s.RestoreBlocked {
		return fmt.Errorf("%w: a successful restore is required", ErrConflict)
	}
	s.Operation = &op
	if err := m.save(ctx, cm, s); err != nil {
		return err
	}
	m.workers[id] = true
	return nil
}

func (s settings) backupIndex(id string) int {
	for i, record := range s.Backups {
		if record.ID == id {
			return i
		}
	}
	return -1
}

func (m *Manager) runOperation(ctx context.Context, id string, op backupOperation) error {
	defer func() {
		m.mu.Lock()
		delete(m.workers, id)
		m.mu.Unlock()
	}()
	result := op.Result
	if result == nil {
		operationErr, err := m.runWorker(ctx, id, op)
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			// The next reconciliation can observe the same Pod and finish the operation.
			return ctx.Err()
		}
		message := ""
		if operationErr != nil {
			message = operationErr.Error()
		}
		cm, s, err := m.load(ctx, id)
		if err != nil {
			return err
		}
		s.Operation.Result = &message
		if err := m.save(ctx, cm, s); err != nil {
			return err
		}
		result = &message
	}
	if err := m.removeWorker(ctx, id, op); err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	cm, s, err := m.load(ctx, id)
	if err != nil {
		return err
	}
	s.Operation, s.OperationError = nil, *result
	if *result == "" {
		switch op.Kind {
		case "backup":
			s.Backups = append(s.Backups, backupRecord{Backup: op.Backup, Config: s.Config})
			if op.ApplyPending {
				s.Config, s.Pending = *s.Pending, nil
				s.Edits = nil
				s.Enabled, s.Started, s.Revision = true, true, rand.Text()
			}
		case "restore":
			config := s.Backups[s.backupIndex(op.Backup.ID)].Config
			config.Name, config.Subdomain = s.Config.Name, s.Config.Subdomain
			config.CPU, config.Heap, config.Storage = s.Config.CPU, s.Config.Heap, s.Config.Storage
			// The backup's icon is restored only if its entry survived pruning; otherwise the server runs without an icon.
			if _, ok := cm.BinaryData[iconKey(config.IconHash)]; !ok {
				config.IconHash = ""
			}
			s.Config, s.Pending, s.Revision = config, nil, rand.Text()
			s.RestoreBlocked = false
			s.Edits = nil
			// The restored world brings its own whitelist.json and ops.json. Re-sync the desired state
			// on the next reconcile; ops granted only by the restored file stay until the list changes.
			s.PlayersSync = ""
		case "delete":
			i := s.backupIndex(op.Backup.ID)
			s.Backups = append(s.Backups[:i], s.Backups[i+1:]...)
		}
	} else if op.Kind == "restore" {
		s.RestoreBlocked = true
	}
	if err := m.save(ctx, cm, s); err != nil {
		return err
	}
	err = m.sync(ctx, id, s)
	if *result != "" {
		err = errors.Join(errors.New(*result), err)
	}
	return err
}

func (m *Manager) resumeOperation(ctx context.Context, id string, op backupOperation) {
	if !m.workers[id] {
		m.workers[id] = true
		go m.runOperation(ctx, id, op)
	}
}

const automaticRetention = 7

var kst = time.FixedZone("KST", 9*60*60)

func (m *Manager) scheduleBackup(ctx context.Context, cm *core.ConfigMap, id string, s settings) error {
	if s.RestoreBlocked || (!s.Started && s.Revision == "") {
		return nil
	}
	now := time.Now().In(kst).Add(-4 * time.Hour)
	day := now.Format(time.DateOnly)
	var automatic []Backup
	for _, record := range s.Backups {
		if record.Automatic {
			automatic = append(automatic, record.Backup)
		}
	}
	var op backupOperation
	if len(automatic) > automaticRetention {
		sort.SliceStable(automatic, func(i, j int) bool {
			return automatic[i].CreatedAt.Before(automatic[j].CreatedAt)
		})
		op = newBackupOperation("delete", automatic[0].ID, false)
	} else if s.LastDaily != day {
		op = newBackupOperation("backup", "", true)
		s.LastDaily = day
	} else {
		return nil
	}
	if err := m.beginOperation(ctx, cm, id, s, op); err != nil {
		return err
	}
	go m.runOperation(ctx, id, op)
	return nil
}
