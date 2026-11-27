package device

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

func keyBlob(input []byte) windows.DataBlob {
	return windows.DataBlob{Size: uint32(len(input)), Data: &input[0]}
}

func copyBlob(blob windows.DataBlob) []byte {
	defer windows.LocalFree(windows.Handle(uintptr(unsafe.Pointer(blob.Data))))
	return append([]byte(nil), unsafe.Slice(blob.Data, int(blob.Size))...)
}

func sealSeed(input []byte) ([]byte, error) {
	data := keyBlob(input)
	var encrypted windows.DataBlob
	if err := windows.CryptProtectData(&data, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &encrypted); err != nil {
		return nil, err
	}
	return copyBlob(encrypted), nil
}
func openSeed(input []byte) ([]byte, error) {
	if len(input) == 0 {
		return nil, errors.New("device key is empty")
	}
	data := keyBlob(input)
	var seed windows.DataBlob
	if err := windows.CryptUnprotectData(&data, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &seed); err != nil {
		return nil, err
	}
	return copyBlob(seed), nil
}
