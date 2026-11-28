package objectcrypto

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

const profilePrefix = "v2:"

func (p Profile) MarshalYAML() (any, error) {
	fields := map[string]any{}
	if p.Enabled != nil {
		fields["enabled"] = *p.Enabled
	}
	if p.Fingerprint == "" {
		return fields, p.ValidateConfig()
	}
	value, err := p.ConfigFingerprint()
	if err != nil {
		return nil, err
	}
	fields["fingerprint"] = value
	return fields, nil
}

func (p Profile) ConfigFingerprint() (string, error) {
	if err := p.Validate(); err != nil {
		return "", err
	}
	return profilePrefix + hex.EncodeToString(p.profileBytes()), nil
}

func (p Profile) profileBytes() []byte {
	data := make([]byte, 52)
	salt, _ := hex.DecodeString(p.Salt)
	digest, _ := hex.DecodeString(p.Fingerprint)
	copy(data[:16], salt)
	binary.BigEndian.PutUint32(data[16:20], p.Iterations)
	copy(data[20:], digest)
	return data
}

func (p *Profile) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("%w: expected an encryption profile mapping", ErrFormat)
	}
	for i := 0; i < len(node.Content); i += 2 {
		switch name := node.Content[i].Value; name {
		case "enabled", "fingerprint":
		default:
			return fmt.Errorf("unknown encryption field %q", name)
		}
	}
	var fields struct {
		Enabled     *bool  `yaml:"enabled"`
		Fingerprint string `yaml:"fingerprint"`
	}
	if err := node.Decode(&fields); err != nil {
		return err
	}
	profile := Profile{Enabled: fields.Enabled}
	if fields.Fingerprint != "" {
		var err error
		profile, err = ParseConfigFingerprint(fields.Fingerprint)
		if err != nil {
			return err
		}
		profile.Enabled = fields.Enabled
	}
	if err := profile.ValidateConfig(); err != nil {
		return err
	}
	*p = profile
	return nil
}

func ParseConfigFingerprint(value string) (Profile, error) {
	encoded, ok := strings.CutPrefix(value, profilePrefix)
	data, err := hex.DecodeString(encoded)
	if !ok || err != nil || len(data) != 52 {
		return Profile{}, fmt.Errorf("%w: invalid or unsupported profile fingerprint", ErrFormat)
	}
	profile := profileFromBytes(data)
	return profile, profile.Validate()
}

func profileFromBytes(data []byte) Profile {
	return Profile{
		Salt: hex.EncodeToString(data[:16]), Iterations: binary.BigEndian.Uint32(data[16:20]),
		Fingerprint: hex.EncodeToString(data[20:]),
	}
}

func (p *Profile) Disabled() bool { return p != nil && p.Enabled != nil && !*p.Enabled }

func (p *Profile) Pending() bool {
	return p != nil && p.Enabled != nil && *p.Enabled && p.Fingerprint == ""
}

func (p Profile) ValidateConfig() error {
	if p.Fingerprint == "" && p.Enabled != nil && p.Salt == "" && p.Iterations == 0 {
		return nil
	}
	return p.Validate()
}
