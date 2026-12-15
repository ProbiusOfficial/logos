package api

import (
	"context"
	"fmt"
	"strings"
	"time"

	"logos/internal/generator"
	"logos/internal/model"
)

// GenerateShell calls the payload generator. The shell source and password
// never enter the audit trail; only kind/lang/filename are recorded.
func (c *Core) GenerateShell(req model.GenRequest) (model.GenResult, error) {
	res, err := generator.Generate(req)
	if err != nil {
		c.auditEvent("human", "shell.generate", "", fmt.Sprintf("kind=%s lang=%s → %v", req.Kind, req.Lang, err), false, nil)
		return model.GenResult{}, err
	}
	summary := fmt.Sprintf("kind=%s lang=%s filename=%s", res.Kind, res.Lang, res.Filename)
	c.auditEvent("human", "shell.generate", "", summary, true, nil)
	return res, nil
}

// ListPlugins returns the plugins discovered by the plugin host.
func (c *Core) ListPlugins() []model.PluginInfo {
	if c.plugins == nil {
		return []model.PluginInfo{}
	}
	out := c.plugins.List()
	if out == nil {
		out = []model.PluginInfo{}
	}
	return out
}

// SetPluginEnabled toggles a plugin and audits the change.
func (c *Core) SetPluginEnabled(id string, enabled bool) error {
	id = strings.TrimSpace(id)
	if err := c.plugins.SetEnabled(id, enabled); err != nil {
		summary := fmt.Sprintf("%s enabled=%v 失败：%v", id, enabled, err)
		c.auditEvent("human", "plugin.toggle", "", summary, false, nil)
		c.emit("audit", "plugin.toggle", summary, false, map[string]any{"pluginId": id, "enabled": enabled})
		return err
	}
	state := "已禁用"
	if enabled {
		state = "已启用"
	}
	summary := fmt.Sprintf("%s %s", id, state)
	c.auditEvent("human", "plugin.toggle", "", summary, true, nil)
	c.emit("audit", "plugin.toggle", summary, true, map[string]any{"pluginId": id, "enabled": enabled})
	return nil
}

// InvokePlugin runs one plugin action over the JSON-RPC stdio protocol and
// records it under the plugin actor.
func (c *Core) InvokePlugin(id, action string, params map[string]any) (model.PluginResult, error) {
	id = strings.TrimSpace(id)
	action = strings.TrimSpace(action)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	res, err := c.plugins.Invoke(ctx, id, action, params)

	auditAction := fmt.Sprintf("plugin.%s.%s", id, action)
	var summary string
	var ok bool
	switch {
	case err != nil:
		summary = fmt.Sprintf("%s.%s → %v", id, action, err)
	case !res.OK:
		msg := res.Error
		if msg == "" {
			msg = "failed"
		}
		summary = fmt.Sprintf("%s.%s → %s", id, action, msg)
	default:
		ok = true
		summary = fmt.Sprintf("%s.%s ok", id, action)
		if out := firstLine(res.Output); out != "" {
			summary += " " + truncateRunes(out, 100)
		}
	}
	c.auditEvent("plugin", auditAction, "", summary, ok, nil)
	c.emit("audit", auditAction, summary, ok, map[string]any{
		"pluginId": id,
		"action":   action,
	})
	return res, err
}
