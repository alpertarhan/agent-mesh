package mesh

import (
	"bufio"
	"errors"
	"io"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"testing/iotest"
	"time"
	"unsafe"
)

const (
	testAcceptLimit    = syscall.Errno(10024)
	testKilledExitCode = 1
)

func limitTestLog(uint64) error { return errors.New("RLIMIT_FSIZE is Unix-only") }

func testSecurityDescriptor(t *testing.T, value string) uintptr {
	t.Helper()
	sddl, err := syscall.UTF16PtrFromString(value)
	must(t, err)
	var sd uintptr
	r, _, err := fromSDDL.Call(uintptr(unsafe.Pointer(sddl)), sddlRevision, uintptr(unsafe.Pointer(&sd)), 0)
	if r == 0 {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.LocalFree(syscall.Handle(sd)) })
	return sd
}

func testFileSDDL(t *testing.T, path string) string {
	t.Helper()
	name, err := syscall.UTF16PtrFromString(path)
	must(t, err)
	h, err := syscall.CreateFile(name, readControl, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS|syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	must(t, err)
	defer syscall.CloseHandle(h)
	sddl, err := objectSDDL(h)
	must(t, err)
	return sddl
}

func TestWindowsPrivateDir(t *testing.T) {
	root := socketDir(t)
	good := filepath.Join(root, "create")
	err := CheckPrivateDir(good)
	require(t, errors.Is(err, os.ErrNotExist), "verify-only check on a missing path: %v", err)
	_, err = os.Stat(good)
	require(t, errors.Is(err, os.ErrNotExist), "verify-only check created the directory: %v", err)
	must(t, EnsurePrivateDir(good))
	must(t, EnsurePrivateDir(good))
	must(t, CheckPrivateDir(good))

	user, err := currentUserSID()
	must(t, err)
	protected := "O:" + user + "D:P(A;OICI;FA;;;" + user + ")(A;OICI;FA;;;SY)"
	for _, tc := range []struct{ name, sddl string }{
		{"users", protected + "(A;OICI;FR;;;BU)"},
		{"everyone", protected + "(A;OICI;FR;;;WD)"},
		{"authenticated", protected + "(A;OICI;FR;;;AU)"},
		{"inherit only", protected + "(A;OICIIO;FR;;;WD)"},
		{"conditional", protected + "(XA;OICI;FR;;;" + user + `;(@User.Department == "Finance"))`},
		{"unprotected", strings.Replace(protected, "D:P", "D:", 1)},
		{"no file inheritance", "O:" + user + "D:P(A;;FA;;;" + user + ")(A;OICI;FA;;;SY)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(root, strings.ReplaceAll(tc.name, " ", "-"))
			name, err := syscall.UTF16PtrFromString(path)
			must(t, err)
			sa := syscall.SecurityAttributes{SecurityDescriptor: testSecurityDescriptor(t, tc.sddl)}
			sa.Length = uint32(unsafe.Sizeof(sa))
			must(t, syscall.CreateDirectory(name, &sa))
			err = CheckPrivateDir(path)
			require(t, err != nil, "accepted %s directory", tc.name)
			if tc.name == "unprotected" {
				require(t, strings.Contains(err.Error(), "let agm create it"), "missing directory remedy: %v", err)
			}
			require(t, EnsurePrivateDir(path) != nil, "create-or-check accepted %s directory", tc.name)
		})
	}
	for _, value := range []string{"O:" + user, "O:" + user + "D:NO_ACCESS_CONTROL", "O:SY" + protected[strings.Index(protected, "D:"):]} {
		require(t, !privateDescriptor(value, user), "accepted absent/null DACL or different owner")
	}

	t.Run("conditional string with ace delimiters", func(t *testing.T) {
		literal := "y)(A;OICI;FA;;;" + user
		sd := testSecurityDescriptor(t, protected+`(XA;OICI;FA;;;WD;(@User.x == "`+literal+`"))`)
		var text *uint16
		var n uint32
		r, _, err := toSDDL.Call(sd, sddlRevision, ownerAndDACL, uintptr(unsafe.Pointer(&text)), uintptr(unsafe.Pointer(&n)))
		if r == 0 {
			t.Fatal(err)
		}
		defer syscall.LocalFree(syscall.Handle(uintptr(unsafe.Pointer(text))))
		value := syscall.UTF16ToString(unsafe.Slice(text, n))
		require(t, strings.Contains(value, literal), "Windows did not preserve the fixture's ACE delimiters")
		require(t, !privateDescriptor(value, user), "accepted a conditional ACE containing ACE delimiters")
	})

	link := filepath.Join(root, "junction")
	out, err := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", link, good).CombinedOutput()
	require(t, err == nil, "create test junction: %v: %s", err, out)
	out, err = exec.Command("icacls.exe", link, "/setowner", "*"+user, "/L").CombinedOutput()
	require(t, err == nil, "set test junction owner: %v: %s", err, out)
	out, err = exec.Command("icacls.exe", link, "/inheritancelevel:d", "/L").CombinedOutput()
	require(t, err == nil, "protect test junction DACL: %v: %s", err, out)
	sddl := testFileSDDL(t, link)
	require(t, privateDescriptor(sddl, user), "test junction did not get a private descriptor: %s", sddl)
	require(t, CheckPrivateDir(link) != nil, "accepted a junction with a private descriptor")
}

func TestWindowsSocketPath(t *testing.T) {
	dir := socketDir(t)
	sock := filepath.Join(dir, "s")
	must(t, os.WriteFile(sock, []byte("keep"), 0o600))
	if d, err := Start(sock, dir); err == nil {
		_ = d.Close()
		t.Fatal("started over a regular file")
	}
	data, err := os.ReadFile(sock)
	must(t, err)
	require(t, string(data) == "keep", "refused start changed the regular file")

	long := filepath.Join(dir, strings.Repeat("x", 108-len(dir)-1))
	if d, err := Start(long, dir); err == nil {
		_ = d.Close()
		t.Fatal("started with a 108-byte socket path")
	} else {
		require(t, strings.Contains(err.Error(), "107 bytes"), "wrong path-length error: %v", err)
	}

	link := filepath.Join(dir, "state.lock")
	must(t, os.Symlink(sock, link))
	lock, err := lockState(link)
	if lock != nil {
		must(t, lock.Close())
	}
	require(t, err != nil && strings.Contains(err.Error(), "must not be a reparse point"), "did not reject the lock reparse point: %v", err)
}

func TestWindowsNonASCIIPath(t *testing.T) {
	dir := filepath.Join(socketDir(t), "ağ-ü")
	must(t, EnsurePrivateDir(dir))
	old := compactAt
	compactAt = 1
	t.Cleanup(func() { compactAt = old })
	path := filepath.Join(dir, "mesh.sock")
	d, err := Start(path, dir)
	must(t, err)
	t.Cleanup(func() { _ = d.Close() })

	peer(t, path, "ada") // force creation of state.json
	fi, err := os.Lstat(path)
	must(t, err)
	require(t, fi.Mode().Type() == os.ModeSocket, "expected %s to be a socket, got %v", path, fi.Mode())

	user, err := currentUserSID()
	must(t, err)
	want := map[string]bool{user: true, systemSID: true}
	checkACL := func(path string) {
		t.Helper()
		sddl := testFileSDDL(t, path)
		_, dacl, _ := strings.Cut(sddl, "D:")
		_, aces, _ := strings.Cut(dacl, "(")
		got := map[string]bool{}
		for _, ace := range strings.Split(strings.TrimSuffix(aces, ")"), ")(") {
			p := strings.Split(ace, ";")
			require(t, len(p) == 6 && p[0] == "A" && !strings.Contains(p[1], "IO"), "%s: unexpected ACE in %s", path, sddl)
			got[canonicalSID(p[5])] = true
		}
		require(t, maps.Equal(got, want), "%s: expected only user and SYSTEM in %s", path, sddl)
	}
	checkACL(path)
	must(t, d.Close())
	for _, name := range []string{"state.lock", "state.log", "state.json"} {
		checkACL(filepath.Join(dir, name))
	}
}

type timeoutOnceConn struct {
	net.Conn
	source io.Reader
	reads  int
}

func (c *timeoutOnceConn) SetReadDeadline(time.Time) error { return nil }

func (c *timeoutOnceConn) Read(p []byte) (int, error) {
	c.reads++
	if c.reads == 2 {
		return 0, os.ErrDeadlineExceeded
	}
	return c.source.Read(p)
}

func TestWindowsReadRetriesBelowBufio(t *testing.T) {
	c := &timeoutOnceConn{source: iotest.OneByteReader(strings.NewReader("a\n"))}
	r := bufio.NewReader(socketReader(c))
	line, err := r.ReadString('\n')
	require(t, err == nil && line == "a\n", "partial line was lost after retry: %q, %v", line, err)
	_, err = r.ReadByte()
	require(t, errors.Is(err, io.EOF), "retry hid the close: %v", err)
}
