package api

import (
	"fmt"
	"strings"
	"time"

	"logos/internal/model"
)

const fileTimeout = 60 * time.Second

// ListFiles lists a remote directory through the payload adapter.
func (c *Core) ListFiles(sessionID, path string) ([]model.FileEntry, error) {
	sess, err := c.getSession(strings.TrimSpace(sessionID))
	if err != nil {
		return nil, err
	}
	if isStableSession(sess) {
		return c.stableListFiles(sess, path)
	}
	client, ctx, cancel, err := c.newPayloadClient(sess, fileTimeout)
	if err != nil {
		return nil, err
	}
	defer cancel()
	entries, err := client.List(ctx, path)
	if err != nil {
		return nil, err
	}
	if entries == nil {
		entries = []model.FileEntry{}
	}
	return entries, nil
}

// ReadFile reads a remote file; binary files are returned base64 encoded by
// the payload adapter.
func (c *Core) ReadFile(sessionID, path string) (model.FileContent, error) {
	sess, err := c.getSession(strings.TrimSpace(sessionID))
	if err != nil {
		return model.FileContent{}, err
	}
	if isStableSession(sess) {
		return c.stableReadFile(sess, path)
	}
	client, ctx, cancel, err := c.newPayloadClient(sess, fileTimeout)
	if err != nil {
		return model.FileContent{}, err
	}
	defer cancel()
	return client.Read(ctx, path)
}

// WriteFile writes remote file content. base64 is passed through to the
// payload adapter. The audit summary only contains the path.
func (c *Core) WriteFile(sessionID, path, content string, base64 bool) error {
	sess, err := c.getSession(strings.TrimSpace(sessionID))
	if err != nil {
		return err
	}
	if isStableSession(sess) {
		var raw []byte
		if base64 {
			raw, err = decodeStableBase64(content)
			if err != nil {
				return fmt.Errorf("写入内容不是合法的 base64: %w", err)
			}
		} else {
			raw = []byte(content)
		}
		if err := c.stableWriteFile(sess, path, raw); err != nil {
			return err
		}
		c.auditEvent("human", "file.write", sess.ID, path, true, nil)
		return nil
	}
	client, ctx, cancel, err := c.newPayloadClient(sess, fileTimeout)
	if err != nil {
		return err
	}
	defer cancel()
	if err := client.Write(ctx, path, content, base64); err != nil {
		return err
	}
	c.auditEvent("human", "file.write", sess.ID, path, true, nil)
	return nil
}

// DeleteFile deletes a remote file or directory.
func (c *Core) DeleteFile(sessionID, path string) error {
	sess, err := c.getSession(strings.TrimSpace(sessionID))
	if err != nil {
		return err
	}
	if isStableSession(sess) {
		if err := c.stableDeleteFile(sess, path); err != nil {
			return err
		}
		c.auditEvent("human", "file.delete", sess.ID, path, true, nil)
		return nil
	}
	client, ctx, cancel, err := c.newPayloadClient(sess, fileTimeout)
	if err != nil {
		return err
	}
	defer cancel()
	if err := client.Delete(ctx, path); err != nil {
		return err
	}
	c.auditEvent("human", "file.delete", sess.ID, path, true, nil)
	return nil
}

// Mkdir creates a remote directory.
func (c *Core) Mkdir(sessionID, path string) error {
	sess, err := c.getSession(strings.TrimSpace(sessionID))
	if err != nil {
		return err
	}
	if isStableSession(sess) {
		if err := c.stableMkdir(sess, path); err != nil {
			return err
		}
		c.auditEvent("human", "file.mkdir", sess.ID, path, true, nil)
		return nil
	}
	client, ctx, cancel, err := c.newPayloadClient(sess, fileTimeout)
	if err != nil {
		return err
	}
	defer cancel()
	if err := client.Mkdir(ctx, path); err != nil {
		return err
	}
	c.auditEvent("human", "file.mkdir", sess.ID, path, true, nil)
	return nil
}

// RenameFile renames/moves a remote file.
func (c *Core) RenameFile(sessionID, oldPath, newPath string) error {
	sess, err := c.getSession(strings.TrimSpace(sessionID))
	if err != nil {
		return err
	}
	if isStableSession(sess) {
		if err := c.stableRenameFile(sess, oldPath, newPath); err != nil {
			return err
		}
		c.auditEvent("human", "file.rename", sess.ID, oldPath+" → "+newPath, true, nil)
		return nil
	}
	client, ctx, cancel, err := c.newPayloadClient(sess, fileTimeout)
	if err != nil {
		return err
	}
	defer cancel()
	if err := client.Rename(ctx, oldPath, newPath); err != nil {
		return err
	}
	c.auditEvent("human", "file.rename", sess.ID, oldPath+" → "+newPath, true, nil)
	return nil
}
