package config

import "errors"

// Chunking controls new uploads only. Sizes are uncompressed bytes.
type Chunking struct {
	Mode    string `yaml:"mode"`
	Size    int64  `yaml:"size,omitempty"`
	Min     int64  `yaml:"min,omitempty"`
	Average int64  `yaml:"average,omitempty"`
	Max     int64  `yaml:"max,omitempty"`
}

func (c Chunking) Resolve() (Chunking, error) {
	if c.Mode == "" {
		c.Mode = "whole"
	}
	switch c.Mode {
	case "whole":
		if c.Size != 0 || c.Min != 0 || c.Average != 0 || c.Max != 0 {
			return c, errors.New("whole chunking does not accept sizes")
		}
	case "fixed":
		if c.Size == 0 {
			c.Size = 4 << 20
		}
		if c.Size < 1 || c.Size > 1<<30 || c.Min != 0 || c.Average != 0 || c.Max != 0 {
			return c, errors.New("fixed chunking requires size between 1 and 1073741824, without CDC sizes")
		}
	case "cdc":
		if c.Min == 0 {
			c.Min = 1 << 20
		}
		if c.Average == 0 {
			c.Average = 4 << 20
		}
		if c.Max == 0 {
			c.Max = 16 << 20
		}
		if c.Size != 0 || c.Min < 1 || c.Min > c.Average || c.Average > c.Max || c.Max > 1<<30 || c.Average&(c.Average-1) != 0 {
			return c, errors.New("cdc requires 1 <= min <= average <= max <= 1073741824; average must be a power of two")
		}
	default:
		return c, errors.New("chunking mode must be whole, fixed or cdc")
	}
	return c, nil
}
