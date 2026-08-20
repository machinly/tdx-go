//go:build !windows || !amd64

package driver

func Open(Config) (Driver, error) { return nil, ErrUnsupported }
