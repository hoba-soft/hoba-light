package objectcrypto

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

const profilePrefix = "v1:"

// MarshalYAML keeps the public profile parameters in one configuration field.
func (p Profile) MarshalYAML() (any, error) {
	fields := map[string]any{}
	if p.Enabled != nil {
		fields["enabled"] = *p.Enabled
	}
	if p.Fingerprint == "" {
		return fields, p.ValidateConfig()
	}
	if err := p.Validate(); err != nil {
		return nil, err
	}
	var data [57]byte
	salt, _ := hex.DecodeString(p.Salt)
	digest, _ := hex.DecodeString(p.Fingerprint)
	copy(data[:16], salt)
	binary.BigEndian.PutUint32(data[16:20], p.Memory)
	binary.BigEndian.PutUint32(data[20:24], p.Iterations)
	data[24] = p.Parallelism
	copy(data[25:], digest)
	fields["fingerprint"] = profilePrefix + hex.EncodeToString(data[:])
	return fields, nil
}

func (p *Profile) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("%w: expected an encryption profile mapping", ErrFormat)
	}
	for i := 0; i < len(node.Content); i += 2 {
		switch name := node.Content[i].Value; name {
		case "enabled", "fingerprint", "salt", "memory_kib", "iterations", "parallelism":
		default:
			return fmt.Errorf("unknown encryption field %q", name)
		}
	}
	type legacyProfile Profile
	var legacy legacyProfile
	if err := node.Decode(&legacy); err != nil {
		return err
	}
	profile := Profile(legacy)
	if encoded, ok := strings.CutPrefix(profile.Fingerprint, profilePrefix); ok {
		data, err := hex.DecodeString(encoded)
		if err != nil || len(data) != 57 || profile.Salt != "" || profile.Memory != 0 || profile.Iterations != 0 || profile.Parallelism != 0 {
			return fmt.Errorf("%w: invalid profile fingerprint", ErrFormat)
		}
		profile = Profile{
			Enabled: legacy.Enabled,
			Salt:    hex.EncodeToString(data[:16]), Memory: binary.BigEndian.Uint32(data[16:20]),
			Iterations: binary.BigEndian.Uint32(data[20:24]), Parallelism: data[24],
			Fingerprint: hex.EncodeToString(data[25:]),
		}
	}
	if err := profile.ValidateConfig(); err != nil {
		return err
	}
	*p = profile
	return nil
}

// Disabled reports an explicit plaintext override.
func (p *Profile) Disabled() bool { return p != nil && p.Enabled != nil && !*p.Enabled }

// Pending reports an enabled profile that has not been initialized.
func (p *Profile) Pending() bool {
	return p != nil && p.Enabled != nil && *p.Enabled && p.Fingerprint == ""
}

func (p Profile) ValidateConfig() error {
	if p.Fingerprint == "" && p.Enabled != nil && p.Salt == "" && p.Memory == 0 && p.Iterations == 0 && p.Parallelism == 0 {
		return nil
	}
	return p.Validate()
}
