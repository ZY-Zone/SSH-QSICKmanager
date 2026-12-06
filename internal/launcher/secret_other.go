//go:build !windows

package launcher

import "encoding/base64"

func protectSecret(plain []byte) ([]byte, error) {
	out := make([]byte, base64.StdEncoding.EncodedLen(len(plain)))
	base64.StdEncoding.Encode(out, plain)
	return out, nil
}

func unprotectSecret(encrypted []byte) ([]byte, error) {
	out := make([]byte, base64.StdEncoding.DecodedLen(len(encrypted)))
	n, err := base64.StdEncoding.Decode(out, encrypted)
	if err != nil {
		return nil, err
	}
	return out[:n], nil
}
