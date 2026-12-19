package main

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// LastWriteTime alone is user-settable. Read ChangeTime from the open handle,
// together with a volume-scoped file ID to distinguish atomic replacements.
func revision(f *os.File, info os.FileInfo) fileRevision {
	var id windows.ByHandleFileInformation
	// FILE_BASIC_INFO has four LARGE_INTEGERs followed by DWORD + padding.
	var basic struct {
		Created, Accessed, Written, Changed int64
		Attributes, Padding                 uint32
	}
	h := windows.Handle(f.Fd())
	if windows.GetFileInformationByHandle(h, &id) != nil ||
		windows.GetFileInformationByHandleEx(h, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&basic)), uint32(unsafe.Sizeof(basic))) != nil ||
		basic.Changed == 0 || id.FileIndexHigh == 0 && id.FileIndexLow == 0 {
		return fileRevision{}
	}
	return fileRevision{
		Volume: uint64(id.VolumeSerialNumber), ID: uint64(id.FileIndexHigh)<<32 | uint64(id.FileIndexLow),
		Created: basic.Created, Changed: basic.Changed, Modified: basic.Written, Size: info.Size(),
	}
}
