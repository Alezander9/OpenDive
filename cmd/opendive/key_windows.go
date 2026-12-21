package main

import (
	"syscall"
	"unsafe"
)

// A provider's key lives in the Windows Credential Manager as a generic
// credential named OpenDive/<provider>, readable only by this user.
var (
	advapi     = syscall.NewLazyDLL("advapi32.dll")
	pCredRead  = advapi.NewProc("CredReadW")
	pCredWrite = advapi.NewProc("CredWriteW")
	pCredFree  = advapi.NewProc("CredFree")
)

type credential struct {
	Flags          uint32
	Type           uint32
	TargetName     *uint16
	Comment        *uint16
	LastWritten    [2]uint32
	BlobSize       uint32
	Blob           *byte
	Persist        uint32
	AttributeCount uint32
	Attributes     uintptr
	TargetAlias    *uint16
	UserName       *uint16
}

const credGeneric, persistLocal = 1, 2

// storedKey is provider id's key in the Credential Manager, or "".
func storedKey(id string) string {
	var c *credential
	if r, _, _ := pCredRead.Call(uintptr(unsafe.Pointer(syscall.StringToUTF16Ptr("OpenDive/"+id))), credGeneric, 0, uintptr(unsafe.Pointer(&c))); r == 0 {
		return ""
	}
	defer pCredFree.Call(uintptr(unsafe.Pointer(c)))
	return string(unsafe.Slice(c.Blob, c.BlobSize))
}

// setKey puts provider id's key in the Credential Manager.
func setKey(id, k string) error {
	b := []byte(k)
	c := credential{Type: credGeneric, TargetName: syscall.StringToUTF16Ptr("OpenDive/" + id), UserName: syscall.StringToUTF16Ptr(id), BlobSize: uint32(len(b)), Persist: persistLocal}
	if len(b) > 0 {
		c.Blob = &b[0]
	}
	if r, _, err := pCredWrite.Call(uintptr(unsafe.Pointer(&c)), 0); r == 0 {
		return err
	}
	return nil
}
