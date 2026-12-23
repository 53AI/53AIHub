//go:build !windows

package docker

import "syscall"

// openNoFollow 阻止最后一段路径是软链，配合 resolveHostPath 收敛 TOCTOU 窗口
const openNoFollow = syscall.O_NOFOLLOW
