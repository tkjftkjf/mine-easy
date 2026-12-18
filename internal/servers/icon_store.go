package servers

import (
	"context"
	"strings"

	core "k8s.io/api/core/v1"
)

const iconKeyPrefix = "icon-"

// iconKey names the settings ConfigMap binaryData entry holding the PNG for one hash.
// Keys are content-addressed so staged and applied icons can coexist until one is pruned.
func iconKey(hash string) string { return iconKeyPrefix + hash }

// SetIcon stores a new icon. Running servers stage it as pending; stopped servers apply it at once.
func (m *Manager) SetIcon(ctx context.Context, id string, data []byte, contentType string) (Server, error) {
	png, hash, err := normalizeIcon(data, contentType)
	if err != nil {
		return Server{}, err
	}
	return m.stageIcon(ctx, id, png, hash)
}

// DeleteIcon removes the icon from the server's next configuration.
func (m *Manager) DeleteIcon(ctx context.Context, id string) (Server, error) {
	return m.stageIcon(ctx, id, nil, "")
}

// Icon returns the PNG the server will use: the pending icon if one is staged, otherwise the applied one.
func (m *Manager) Icon(ctx context.Context, id string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cm, s, err := m.load(ctx, id)
	if err != nil {
		return nil, err
	}
	data, ok := cm.BinaryData[iconKey(s.target().IconHash)]
	if !ok {
		return nil, ErrNotFound
	}
	return data, nil
}

func (m *Manager) stageIcon(ctx context.Context, id string, png []byte, hash string) (Server, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cm, s, err := m.load(ctx, id)
	if err != nil {
		return Server{}, err
	}
	if err := s.available(); err != nil {
		return Server{}, err
	}
	c := s.target()
	c.IconHash = hash
	if png != nil {
		if cm.BinaryData == nil {
			cm.BinaryData = make(map[string][]byte)
		}
		cm.BinaryData[iconKey(hash)] = png
	}
	s.stage(c)
	if err := m.save(ctx, cm, s); err != nil {
		return Server{}, err
	}
	return m.apply(ctx, id, s)
}

// pruneIcons drops icon entries that neither the applied nor the pending config references.
// Restore keeps an icon only when its entry still exists, so a backup whose icon was pruned loses it.
func pruneIcons(cm *core.ConfigMap, s settings) {
	keep := map[string]bool{iconKey(s.Config.IconHash): true, iconKey(s.target().IconHash): true}
	for key := range cm.BinaryData {
		if strings.HasPrefix(key, iconKeyPrefix) && !keep[key] {
			delete(cm.BinaryData, key)
		}
	}
}
