package core

import (
	"context"
	"strings"
)

const generalContextKey = "general_context"

// maxGeneralContextBytes caps the user's General instructions.
const maxGeneralContextBytes = 32 << 10

// GeneralContext is the user's General instructions for every cat on this node ("" when unset).
func (m *Manager) GeneralContext(ctx context.Context) string {
	v, _ := m.DB.GetSetting(ctx, generalContextKey)
	return v
}

// SetGeneralContext stores the General instructions. Whitespace-only text is stored as empty.
func (m *Manager) SetGeneralContext(ctx context.Context, text string) error {
	if len(text) > maxGeneralContextBytes {
		return badf("general instructions are over %d bytes", maxGeneralContextBytes)
	}
	if strings.TrimSpace(text) == "" {
		text = ""
	}
	return m.DB.SetSetting(ctx, generalContextKey, text)
}
