package config

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func writeBinary(t *testing.T, dir string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(dir, "input-bin")
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho hi\n"), mode); err != nil {
		t.Fatalf("write input: %v", err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatalf("chmod input: %v", err)
	}
	return path
}

func TestAttachConfigPreservesModeAndRoundTrips(t *testing.T) {
	dir := t.TempDir()
	input := writeBinary(t, dir, 0750)
	output := filepath.Join(dir, "output-bin")

	daemon := []byte("transport: {type: socket}\n")
	client := []byte("transport: {type: socket, address: /tmp/x.sock}\n")
	relay := []byte("dns: {enabled: false}\n")

	if err := AttachConfigToFile(input, output, daemon, client, relay); err != nil {
		t.Fatalf("AttachConfigToFile: %v", err)
	}

	info, err := os.Stat(output)
	if err != nil {
		t.Fatalf("stat output: %v", err)
	}
	if info.Mode().Perm() != 0750 {
		t.Fatalf("output mode = %04o, want 0750", info.Mode().Perm())
	}
	if !HasAttachedConfig(output) {
		t.Fatal("HasAttachedConfig returned false")
	}

	gotD, gotC, gotR, err := ReadAttachedConfig(output)
	if err != nil {
		t.Fatalf("ReadAttachedConfig: %v", err)
	}
	if !bytes.Equal(gotD, daemon) || !bytes.Equal(gotC, client) || !bytes.Equal(gotR, relay) {
		t.Fatalf("round-trip mismatch: daemon=%q client=%q relay=%q", gotD, gotC, gotR)
	}

	// Re-attaching should replace rather than append duplicate configs.
	daemon2 := []byte("transport: {type: socket, address: /tmp/y.sock}\n")
	output2 := filepath.Join(dir, "output-bin-2")
	if err := AttachConfigToFile(output, output2, daemon2, nil, nil); err != nil {
		t.Fatalf("reattach: %v", err)
	}
	gotD, gotC, gotR, err = ReadAttachedConfig(output2)
	if err != nil {
		t.Fatalf("ReadAttachedConfig after reattach: %v", err)
	}
	if !bytes.Equal(gotD, daemon2) || len(gotC) != 0 || len(gotR) != 0 {
		t.Fatalf("reattach returned stale config: daemon=%q client=%q relay=%q", gotD, gotC, gotR)
	}
}

func TestAttachedConfigRejectsLengthOverflow(t *testing.T) {
	// A file whose uint32 length fields sum to more than 4 GiB (and would
	// wrap to a small value in 32-bit arithmetic) must be rejected.
	var buf bytes.Buffer
	buf.Write(make([]byte, 64))
	lengths := make([]byte, 12)
	binary.LittleEndian.PutUint32(lengths[0:4], math.MaxUint32) // relay
	binary.LittleEndian.PutUint32(lengths[4:8], 1)              // client
	binary.LittleEndian.PutUint32(lengths[8:12], 1)             // daemon
	buf.Write(lengths)
	buf.WriteString(attachedConfigMagic)
	data := buf.Bytes()

	path := filepath.Join(t.TempDir(), "overflow-bin")
	if err := os.WriteFile(path, data, 0755); err != nil {
		t.Fatalf("write overflow file: %v", err)
	}
	if _, _, _, err := ReadAttachedConfig(path); err == nil {
		t.Fatal("ReadAttachedConfig accepted overflowing lengths")
	}
	if _, err := stripAttachedConfig(data); err == nil {
		t.Fatal("stripAttachedConfig accepted overflowing lengths")
	}
}

func TestValidateAttachedLength(t *testing.T) {
	if err := validateAttachedLength("daemon", int64(math.MaxUint32)); err != nil {
		t.Fatalf("max uint32 length rejected: %v", err)
	}
	if err := validateAttachedLength("daemon", int64(math.MaxUint32)+1); err == nil {
		t.Fatal("expected oversized config length to be rejected")
	}
	if err := validateAttachedLength("daemon", -1); err == nil {
		t.Fatal("expected negative config length to be rejected")
	}
}
