package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"path/filepath"
	"time"
)

func readBridgeKey(path string) ([]byte, error) {
	if !filepath.IsAbs(path) {
		return nil, sourceUnsupported()
	}
	f, err := openProfileFile(path)
	if err != nil {
		return nil, sourceUnsupported()
	}
	defer f.Close()
	key, err := io.ReadAll(io.LimitReader(f, 33))
	if err != nil || len(key) != 32 {
		return nil, sourceUnsupported()
	}
	return key, nil
}

// A stream reply follows the authenticated JSON envelope on this connection.
// Only a named operation with a declared, bounded size may use it.
type nativeStream func(io.Reader, int64) error

// All local pipe providers authenticate both ends before sending native data.
// Cancellation closes only this request, never the owning application.
func bridgeCall(ctx context.Context, dial func(context.Context, string) (net.Conn, error), name string, key []byte, command map[string]any, out any) error {
	dialCtx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	conn, err := dial(dialCtx, name)
	if err != nil {
		return errors.New("Native host is unavailable")
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if err := exchangeNative(conn, key, command, out); err != nil {
		return err
	}
	return nil
}

func exchangeNative(c net.Conn, key []byte, command map[string]any, out any) error {
	if err := c.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}
	nonce := make([]byte, 32)
	if _, err := io.ReadFull(c, nonce); err != nil {
		return err
	}
	proof := func(role byte) []byte {
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte{role})
		mac.Write(nonce)
		return mac.Sum(nil)
	}
	if _, err := c.Write(proof(1)); err != nil {
		return err
	}
	response := make([]byte, 32)
	if _, err := io.ReadFull(c, response); err != nil || !hmac.Equal(response, proof(2)) {
		return sourceAccessChanged()
	}
	data, err := json.Marshal(command)
	if err != nil || len(data) > 1<<20 {
		return sourceUnsupported()
	}
	if err = c.SetDeadline(time.Now().Add(90 * time.Second)); err != nil {
		return err
	}
	if err = binary.Write(c, binary.LittleEndian, uint32(len(data))); err != nil {
		return err
	}
	if _, err = c.Write(data); err != nil {
		return err
	}
	var length uint32
	if err = binary.Read(c, binary.LittleEndian, &length); err != nil {
		return err
	}
	if length == 0 || length > 8<<20 {
		return errors.New("Invalid native reply length")
	}
	body := make([]byte, length)
	if _, err = io.ReadFull(c, body); err != nil {
		return err
	}
	var status struct{ Refused bool }
	if json.Unmarshal(body, &status) != nil || status.Refused {
		return errors.New("Native host refused this operation")
	}
	if receive, ok := out.(nativeStream); ok {
		var header struct{ Size int64 }
		if json.Unmarshal(body, &header) != nil || header.Size <= 0 || header.Size > artifactMax {
			return unavailableImage()
		}
		return receive(io.LimitReader(c, header.Size), header.Size)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(body, out)
}
