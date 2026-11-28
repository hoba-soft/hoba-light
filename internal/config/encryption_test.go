package config

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestEncryptionSecretsValidationAndSerialization(t *testing.T) {
	for _, name := range []string{"HOBALIGHT_PASSWORD", "HOBALIGHT_PASSWORDS", "HOBALIGHT_KEYS"} {
		t.Setenv(name, "")
	}
	c := Config{Passwords: []string{"never-serialize-this"}}
	for _, marshal := range []func(any) ([]byte, error){json.Marshal, yaml.Marshal} {
		b, e := marshal(c)
		if e != nil || strings.Contains(string(b), "never-serialize-this") {
			t.Fatal("secret serialized", e)
		}
	}
	t.Setenv("HOBALIGHT_PASSWORDS", `["read-password",7]`)
	if _, e := c.EncryptionRing(); e == nil || strings.Contains(e.Error(), "read-password") {
		t.Fatal("invalid input or secret leaked", e)
	}
	t.Setenv("HOBALIGHT_PASSWORDS", `["read-password"]`)
	t.Setenv("HOBALIGHT_KEYS", `["not-a-key"]`)
	if _, e := c.EncryptionRing(); e == nil || strings.Contains(e.Error(), "not-a-key") {
		t.Fatal("invalid key or secret leaked", e)
	}
	t.Setenv("HOBALIGHT_KEYS", `["`+strings.Repeat("ab", 32)+`"]`)
	if _, e := c.EncryptionRing(); e != nil {
		t.Fatal(e)
	}
}

func TestNumberedPasswordEnvironment(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  []string
		want []string
	}{
		{"primary", []string{"HOBALIGHT_PASSWORD=base"}, []string{"base"}},
		{"all slots", []string{"HOBALIGHT_PASSWORD=base", "HOBALIGHT_PASSWORD_1=one", "HOBALIGHT_PASSWORD_3=three", "HOBALIGHT_PASSWORD_2=two", "HOBALIGHT_PASSWORD_10=ten"}, []string{"base", "one", "two", "three", "ten"}},
		{"primary and numbered", []string{"HOBALIGHT_PASSWORD=base", "HOBALIGHT_PASSWORD_1=one", "HOBALIGHT_PASSWORD_3=three"}, []string{"base", "one", "three"}},
		{"numbered only", []string{"HOBALIGHT_PASSWORD_1=one", "HOBALIGHT_PASSWORD_7=seven"}, []string{"one", "seven"}},
		{"empty ignored", []string{"HOBALIGHT_PASSWORD=base", "HOBALIGHT_PASSWORD_1="}, []string{"base"}},
		{"literal values", []string{"HOBALIGHT_PASSWORD_2=a=b;\"c\"\nline", "HOBALIGHT_PASSWORD_0=ignored", "HOBALIGHT_PASSWORD_01=ignored", "HOBALIGHT_PASSWORD_+2=ignored", "HOBALIGHT_PASSWORD_x=ignored"}, []string{"a=b;\"c\"\nline"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := environmentPasswords(tc.env)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("unexpected password slot selection")
			}
		})
	}
}

func TestSourceEncryptionConfiguration(t *testing.T) {
	profile := `salt: 01010101010101010101010101010101
memory_kib: 8192
iterations: 1
parallelism: 1
fingerprint: ` + strings.Repeat("02", 32)
	for _, tc := range []struct {
		name, value string
		fail        bool
	}{
		{"profile", "encryption:\n  " + strings.ReplaceAll(profile, "\n", "\n  "), false},
		{"inherit", "encryption: null", false},
		{"no disable", "encryption: false", true},
		{"unknown field", "encryption:\n  " + strings.ReplaceAll(profile, "\n", "\n  ") + "\n  disabled: true", true},
		{"invalid profile", "encryption: {}", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var source Source
			e := yaml.Unmarshal([]byte("path: ./data\n"+tc.value), &source)
			if (e != nil) != tc.fail {
				t.Fatal(e)
			}
		})
	}
}
