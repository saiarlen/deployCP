//go:build linux && cgo

package hostops

/*
#include <linux/bpf.h>
#include <errno.h>
#include <netinet/tcp.h>
#include <stddef.h>
#include <sys/syscall.h>
#include <unistd.h>

// CGROUP_SKB runs on traffic for this service's sockets only. Pass loopback
// and replies to outbound connections. Drop external traffic to the configured
// port and to any TCP listener (including an app started on the wrong port).
static int guard_ingress(int dir, int port, int lo) {
#define LOAD(size, field) {BPF_LDX|BPF_MEM|size, BPF_REG_2, BPF_REG_1, offsetof(struct __sk_buff, field), 0}
#define EQ(value, skip) {BPF_JMP|BPF_JEQ|BPF_K, BPF_REG_2, 0, skip, value}
#define RESULT(value) {BPF_ALU64|BPF_MOV|BPF_K, BPF_REG_0, 0, 0, value}
#define DONE {BPF_JMP|BPF_EXIT, 0, 0, 0, 0}
    const struct bpf_insn filter[] = {
        LOAD(BPF_W, ingress_ifindex), EQ(lo, 8),
        LOAD(BPF_W, local_port), EQ(port, 4),
        LOAD(BPF_DW, sk), EQ(0, 2),
        {BPF_LDX|BPF_MEM|BPF_W, BPF_REG_2, BPF_REG_2, offsetof(struct bpf_sock, state), 0},
        {BPF_JMP|BPF_JNE|BPF_K, BPF_REG_2, 0, 2, TCP_LISTEN},
        RESULT(0), DONE,
        RESULT(1), DONE,
    };
    union bpf_attr load = {
        .prog_type = BPF_PROG_TYPE_CGROUP_SKB,
        .expected_attach_type = BPF_CGROUP_INET_INGRESS,
        .insn_cnt = sizeof(filter)/sizeof(filter[0]),
        .insns = (unsigned long)filter, .license = (unsigned long)"GPL",
    };
    int fd = syscall(SYS_bpf, BPF_PROG_LOAD, &load, sizeof(load));
    if (fd < 0) return -1;
    union bpf_attr attach = {
        .target_fd = dir, .attach_bpf_fd = fd,
        .attach_type = BPF_CGROUP_INET_INGRESS, .attach_flags = BPF_F_ALLOW_MULTI,
    };
    int rc = syscall(SYS_bpf, BPF_PROG_ATTACH, &attach, sizeof(attach));
    int saved = errno;
    close(fd);
    errno = saved;
    return rc;
}
*/
import "C"

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
)

// The kernel removes the filter with the service cgroup. systemd may put
// ExecStartPre in a .control child. Never attach to a slice or another unit.
func GuardRuntime(unit, value string) error {
	port, err := strconv.Atoi(value)
	if os.Geteuid() != 0 || !appUnit.MatchString(unit) || err != nil || port < 1024 || port > 65535 {
		return denied
	}
	path := "/system.slice/" + unit + ".service"
	data, err := os.ReadFile("/proc/self/cgroup")
	if err != nil || strings.TrimSuffix(strings.TrimSpace(string(data)), "/.control") != "0::"+path {
		return denied
	}
	dir, err := os.Open("/sys/fs/cgroup" + path)
	if err != nil {
		return err
	}
	defer dir.Close()
	lo, err := net.InterfaceByName("lo")
	if err != nil || lo.Flags&net.FlagLoopback == 0 {
		return denied
	}
	if rc, e := C.guard_ingress(C.int(dir.Fd()), C.int(port), C.int(lo.Index)); rc != 0 {
		return fmt.Errorf("runtime ingress protection unavailable: %w", e)
	}
	return nil
}
