//go:build darwin

package reducer

// O_EXEC (0x40000000) combined with O_DIRECTORY is Darwin's O_SEARCH, which
// permits traversing execute-only (0111) directories with openat without
// requiring read permission.
const junitDirSearchFlag = 0x40000000
