package codexshim

import "golang.org/x/sys/windows"

// Windows releases the handle even after an abrupt exit. This only coordinates
// Filo's own runtime publication, never a native conversation writer.
func claimPublication(path string) (func(), error) {
	name, err := windows.UTF16PtrFromString(path + ".publisher")
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_WRITE|windows.DELETE, 0, nil,
		windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_TEMPORARY|windows.FILE_FLAG_DELETE_ON_CLOSE, 0)
	if err != nil {
		return nil, err
	}
	return func() { _ = windows.CloseHandle(handle) }, nil
}
