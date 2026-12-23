//go:build windows

package docker

// openNoFollow 在 Windows 上无对应语义，路径包含性由 resolveHostPath 保证
const openNoFollow = 0
