package mesh

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	sddlRevision = 1
	fileObject   = 1
	ownerAndDACL = 0x5
	readControl  = 0x20000
	systemSID    = "S-1-5-18"
)

// advapi32 and kernel32 are KnownDLLs, mapped from System32 regardless of the search path.
var (
	advapi          = syscall.NewLazyDLL("advapi32.dll")
	fromSDDL        = advapi.NewProc("ConvertStringSecurityDescriptorToSecurityDescriptorW")
	toSDDL          = advapi.NewProc("ConvertSecurityDescriptorToStringSecurityDescriptorW")
	getSecurityInfo = advapi.NewProc("GetSecurityInfo")
	kernel          = syscall.NewLazyDLL("kernel32.dll")
	moveFileEx      = kernel.NewProc("MoveFileExW")
	loadLibraryEx   = kernel.NewProc("LoadLibraryExW")
)

// crypt32 is not a KnownDLL everywhere, so it is loaded from System32 only.
var crypt32 = sync.OnceValues(func() (*syscall.DLL, error) {
	const searchSystem32 = 0x800
	name, err := syscall.UTF16PtrFromString("crypt32.dll")
	if err != nil {
		return nil, err
	}
	h, _, err := loadLibraryEx.Call(uintptr(unsafe.Pointer(name)), 0, searchSystem32)
	if h == 0 {
		return nil, fmt.Errorf("load crypt32.dll: %w", err)
	}
	return &syscall.DLL{Name: "crypt32.dll", Handle: syscall.Handle(h)}, nil
})

type dataBlob struct {
	size uint32
	data *byte
}

// dpapi runs CryptProtectData or CryptUnprotectData with a key of this Windows installation. A key of
// the user is out of reach in an SSH login by public key, and lost when an administrator resets the
// password. The directory's access list keeps other users out.
func dpapi(name string, in []byte) ([]byte, error) {
	dll, err := crypt32()
	if err != nil {
		return nil, err
	}
	proc, err := dll.FindProc(name)
	if err != nil {
		return nil, err
	}
	const uiForbidden, localMachine = 0x1, 0x4
	src, out := dataBlob{uint32(len(in)), unsafe.SliceData(in)}, dataBlob{}
	r, _, err := proc.Call(uintptr(unsafe.Pointer(&src)), 0, 0, 0, 0, uiForbidden|localMachine, uintptr(unsafe.Pointer(&out)))
	if r == 0 {
		return nil, fmt.Errorf("%s on this Windows installation: %w", name, err)
	}
	defer syscall.LocalFree(syscall.Handle(uintptr(unsafe.Pointer(out.data))))
	return bytes.Clone(unsafe.Slice(out.data, out.size)), nil
}

// seal encrypts one record or snapshot as one line of base64.
func seal(data []byte) ([]byte, error) {
	blob, err := dpapi("CryptProtectData", data)
	if err != nil {
		return nil, err
	}
	return base64.StdEncoding.AppendEncode(nil, blob), nil
}

func unseal(data []byte) ([]byte, error) {
	if unsealed(data) {
		return data, nil
	}
	blob, err := base64.StdEncoding.AppendDecode(nil, data)
	if err != nil {
		return nil, err
	}
	return dpapi("CryptUnprotectData", blob)
}

// unsealed reports plain JSON, which agm wrote before 1.8.0.
func unsealed(data []byte) bool { return bytes.HasPrefix(data, []byte("{")) }

func currentUserSID() (string, error) {
	token, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return "", err
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return "", err
	}
	return user.User.Sid.String()
}

// EnsurePrivateDir creates path if missing and verifies its ownership and access list.
func EnsurePrivateDir(path string) error {
	user, err := currentUserSID()
	if err != nil {
		return err
	}
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	sddl, err := syscall.UTF16PtrFromString("O:" + user + "D:P(A;OICI;FA;;;" + user + ")(A;OICI;FA;;;SY)")
	if err != nil {
		return err
	}
	var sd uintptr
	r, _, err := fromSDDL.Call(uintptr(unsafe.Pointer(sddl)), sddlRevision, uintptr(unsafe.Pointer(&sd)), 0)
	if r == 0 {
		return err
	}
	defer syscall.LocalFree(syscall.Handle(sd))
	sa := syscall.SecurityAttributes{Length: uint32(unsafe.Sizeof(syscall.SecurityAttributes{})), SecurityDescriptor: sd}
	if err := syscall.CreateDirectory(name, &sa); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return checkWindowsDir(path, user)
}

// CheckPrivateDir refuses reparse points and directories without a private, inheritable access list.
func CheckPrivateDir(path string) error {
	user, err := currentUserSID()
	if err != nil {
		return err
	}
	return checkWindowsDir(path, user)
}

func checkWindowsDir(path, user string) error {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	h, err := syscall.CreateFile(
		name, readControl, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS|syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0,
	)
	if err != nil {
		return &os.PathError{Op: "open", Path: path, Err: err}
	}
	defer syscall.CloseHandle(h)
	var info syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(h, &info); err != nil {
		return err
	}
	if info.FileAttributes&syscall.FILE_ATTRIBUTE_DIRECTORY == 0 || info.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return fmt.Errorf("mesh: %s must be a directory, not a reparse point", path)
	}

	sddl, err := objectSDDL(h)
	if err != nil {
		return err
	}
	if !privateDescriptor(sddl, user) {
		return fmt.Errorf("mesh: %s must be owned by this user with a private inheritable access list; let agm create it", path)
	}
	return nil
}

func objectSDDL(h syscall.Handle) (string, error) {
	var sd uintptr
	r, _, _ := getSecurityInfo.Call(uintptr(h), fileObject, ownerAndDACL, 0, 0, 0, 0, uintptr(unsafe.Pointer(&sd)))
	if r != 0 {
		return "", syscall.Errno(r)
	}
	defer syscall.LocalFree(syscall.Handle(sd))
	var text *uint16
	var n uint32
	r, _, err := toSDDL.Call(sd, sddlRevision, ownerAndDACL, uintptr(unsafe.Pointer(&text)), uintptr(unsafe.Pointer(&n)))
	if r == 0 {
		return "", err
	}
	defer syscall.LocalFree(syscall.Handle(uintptr(unsafe.Pointer(text))))
	return syscall.UTF16ToString(unsafe.Slice(text, n)), nil
}

func canonicalSID(s string) string {
	sid, err := syscall.StringToSid(s)
	if err != nil {
		return ""
	}
	id, _ := sid.String()
	return id
}

func privateDescriptor(sddl, user string) bool {
	owner, dacl, ok := strings.Cut(sddl, "D:")
	if !ok || !strings.HasPrefix(owner, "O:") || canonicalSID(owner[2:]) != user || !strings.HasSuffix(dacl, ")") {
		return false
	}
	flags, aces, ok := strings.Cut(dacl, "(")
	if !ok || !strings.HasPrefix(flags, "P") {
		return false
	}
	inherits := false
	for _, ace := range strings.Split(strings.TrimSuffix(aces, ")"), ")(") {
		p := strings.Split(ace, ";")
		if len(p) != 6 || p[0] != "A" {
			return false
		}
		sid := canonicalSID(p[5])
		if sid != user && sid != systemSID {
			return false
		}
		// A socket must inherit a DACL rather than get the token's default.
		inherits = inherits || sid == user && strings.Contains(p[1], "OI")
	}
	return inherits
}

func lockState(path string) (*os.File, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(
		name, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_ALWAYS,
		syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0,
	)
	if err != nil {
		return nil, &os.PathError{Op: "lock", Path: path, Err: err}
	}
	var info syscall.ByHandleFileInformation
	err = syscall.GetFileInformationByHandle(h, &info)
	if err == nil && info.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		err = fmt.Errorf("mesh: %s must not be a reparse point", path)
	}
	if err != nil {
		syscall.CloseHandle(h)
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

func checkSocketPath(path string) error {
	if len(path) > 107 {
		return fmt.Errorf("mesh: socket path exceeds 107 bytes: %s", path)
	}
	return nil
}

func staleDialError(err error) error {
	const wsaConnectionRefused = syscall.Errno(10061)
	if errors.Is(err, wsaConnectionRefused) {
		return nil
	}
	return err
}

func listenSocket(path string) (net.Listener, error) {
	stale, err := checkSocket(path)
	if err != nil {
		return nil, err
	}
	if stale {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	return net.Listen("unix", path)
}

func acceptResourceError(err error) bool {
	const wsaTooManyFiles = syscall.Errno(10024)
	return errors.Is(err, wsaTooManyFiles)
}

type retryRead struct{ net.Conn }

func socketReader(c net.Conn) io.Reader { return retryRead{c} }

// Windows AF_UNIX can lose a close notification; the next Read can still see EOF.
func (r retryRead) Read(p []byte) (int, error) {
	for {
		if err := r.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
			return 0, err
		}
		n, err := r.Conn.Read(p)
		if n != 0 || !errors.Is(err, os.ErrDeadlineExceeded) {
			return n, err
		}
	}
}

// Windows opens O_APPEND without the write access needed by Truncate.
const logOpenFlags = 0

func appendLog(f *os.File, data []byte) error {
	if _, err := f.Seek(0, io.SeekEnd); err != nil {
		return err
	}
	_, err := f.Write(data)
	return err
}

func replaceSynced(tmp, path string) error {
	from, err := syscall.UTF16PtrFromString(tmp)
	if err != nil {
		return err
	}
	to, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	// Windows cannot sync a directory handle with FlushFileBuffers.
	const replaceExisting, writeThrough = 0x1, 0x8
	r, _, err := moveFileEx.Call(uintptr(unsafe.Pointer(from)), uintptr(unsafe.Pointer(to)), replaceExisting|writeThrough)
	if r == 0 {
		return &os.LinkError{Op: "rename", Old: tmp, New: path, Err: err}
	}
	return nil
}

func alive(pid int) bool {
	h, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return errors.Is(err, syscall.ERROR_ACCESS_DENIED)
	}
	defer syscall.CloseHandle(h)
	state, err := syscall.WaitForSingleObject(h, 0)
	return err == nil && state == syscall.WAIT_TIMEOUT
}
