//go:build windows

package config

import (
	"encoding/base64"
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	crypt32                = syscall.NewLazyDLL("crypt32.dll")
	procCryptProtectData   = crypt32.NewProc("CryptProtectData")
	procCryptUnprotectData = crypt32.NewProc("CryptUnprotectData")
)

type dataBlob struct {
	cbData uint32
	pbData *byte
}

const cryptProtectUIForbidden = 0x1

// ProtectString encrypts a secret string using Windows DPAPI (CurrentUser scope)
// and returns a base64-encoded ciphertext prefixed with "dpapi:".
func ProtectString(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	inBytes := []byte(plaintext)
	inBlob := dataBlob{
		cbData: uint32(len(inBytes)),
		pbData: &inBytes[0],
	}
	var outBlob dataBlob

	r1, _, err := procCryptProtectData.Call(
		uintptr(unsafe.Pointer(&inBlob)),
		0,
		0,
		0,
		0,
		uintptr(cryptProtectUIForbidden),
		uintptr(unsafe.Pointer(&outBlob)),
	)
	if r1 == 0 {
		return "", fmt.Errorf("CryptProtectData failed: %w", err)
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(outBlob.pbData)))

	encrypted := unsafe.Slice(outBlob.pbData, outBlob.cbData)
	out := make([]byte, len(encrypted))
	copy(out, encrypted)
	return "dpapi:" + base64.StdEncoding.EncodeToString(out), nil
}

// UnprotectString decrypts a DPAPI-protected string produced by ProtectString.
func UnprotectString(encoded string) (string, error) {
	if encoded == "" {
		return "", nil
	}
	const prefix = "dpapi:"
	if len(encoded) < len(prefix) || encoded[:len(prefix)] != prefix {
		// Legacy/plain fallback if not encrypted
		return encoded, nil
	}
	raw, err := base64.StdEncoding.DecodeString(encoded[len(prefix):])
	if err != nil {
		return "", fmt.Errorf("invalid base64 secret: %w", err)
	}
	if len(raw) == 0 {
		return "", nil
	}

	inBlob := dataBlob{
		cbData: uint32(len(raw)),
		pbData: &raw[0],
	}
	var outBlob dataBlob

	r1, _, err := procCryptUnprotectData.Call(
		uintptr(unsafe.Pointer(&inBlob)),
		0,
		0,
		0,
		0,
		uintptr(cryptProtectUIForbidden),
		uintptr(unsafe.Pointer(&outBlob)),
	)
	if r1 == 0 {
		return "", fmt.Errorf("CryptUnprotectData failed: %w", err)
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(outBlob.pbData)))

	decrypted := unsafe.Slice(outBlob.pbData, outBlob.cbData)
	return string(decrypted), nil
}
