package integration

import (
	"bytes"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hoba-soft/hoba-light/internal/objectcrypto"
)

func TestReencryptMixedRepository(t *testing.T) {
	c := newCLI(t)
	writeFile(t, filepath.Join(c.source, "plain"), []byte("old plaintext"))
	c.ok("backup", c.source)
	plainSession := c.ids('S')[0]
	old, err := objectcrypto.NewProfile("old fixture password")
	must(t, err)
	config := filepath.Join(c.root, "encrypted.conf")
	yamlFile(t, config, Config{Storage: c.storage, Encryption: &old})
	writeFile(t, filepath.Join(c.source, "encrypted"), []byte("old ciphertext"))
	_, err = c.command(map[string]string{"HOBALIGHT_PASSWORD": "old fixture password"}, "--config", config, "backup", c.source)
	must(t, err)

	var ids []string
	for _, kind := range []byte("BFS") {
		ids = append(ids, c.ids(kind)...)
	}
	original := make(map[string][]byte)
	for _, id := range ids {
		original[id] = readFile(t, c.object(id))
	}
	target, err := objectcrypto.NewProfile("new fixture password")
	must(t, err)
	fingerprint, err := target.ConfigFingerprint()
	must(t, err)
	targetRing, err := objectcrypto.New([]string{"new fixture password"}, nil, &target)
	must(t, err)
	oldRing, err := objectcrypto.New([]string{"old fixture password"}, nil, &old)
	must(t, err)

	service := *c
	service.binary = storageBinary
	env := map[string]string{"HOBALIGHT_PASSWORD": "old fixture password", "HOBALIGHT_NEW_PASSWORD": "wrong"}
	out, err := service.command(env, "reencrypt", "--fingerprint", fingerprint)
	if err == nil || !strings.Contains(out, "new password does not match") {
		t.Fatalf("accepted wrong target password: %v\n%s", err, out)
	}
	for id, data := range original {
		if !bytes.Equal(data, readFile(t, c.object(id))) {
			t.Fatalf("wrong target password changed %s", id)
		}
	}
	env["HOBALIGHT_NEW_PASSWORD"] = "new fixture password"
	out, err = service.command(env, "reencrypt", "--fingerprint", fingerprint)
	if err != nil {
		t.Fatalf("reencrypt: %v\n%s", err, out)
	}
	requireOutput(t, out, fingerprint, "already on target: 0")
	var after []string
	for _, kind := range []byte("BFS") {
		after = append(after, c.ids(kind)...)
	}
	if !reflect.DeepEqual(ids, after) {
		t.Fatalf("object IDs changed: before %v, after %v", ids, after)
	}
	for id, before := range original {
		encoded := readFile(t, c.object(id))
		profile, err := objectcrypto.HeaderProfile(id, bytes.NewReader(encoded))
		must(t, err)
		if profile == nil || profile.Fingerprint != target.Fingerprint {
			t.Fatalf("%s was not moved to the target profile", id)
		}
		want, err := oldRing.Decode(id, before)
		must(t, err)
		got, err := targetRing.Decode(id, encoded)
		must(t, err)
		if !bytes.Equal(want, got) {
			t.Fatalf("%s changed its plaintext", id)
		}
	}
	delete(env, "HOBALIGHT_PASSWORD")
	out, err = service.command(env, "reencrypt", "--fingerprint", fingerprint)
	must(t, err)
	requireOutput(t, out, "Re-encrypted: 0")
	newSecrets := map[string]string{"HOBALIGHT_PASSWORD": env["HOBALIGHT_NEW_PASSWORD"]}
	_, err = service.command(newSecrets, "verify")
	must(t, err)
	dest := filepath.Join(c.root, "restored")
	_, err = c.command(newSecrets, "restore-to", plainSession, ".", dest)
	must(t, err)
	if got := string(readFile(t, filepath.Join(dest, "plain"))); got != "old plaintext" {
		t.Fatal(got)
	}
}
