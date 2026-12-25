//go:build unix

package mcp

import "syscall"

const rootOpenNonBlockFlag = syscall.O_NONBLOCK
