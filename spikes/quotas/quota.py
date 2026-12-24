#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-only
"""Project quotas through the kernel's own calls, as the agent would make them.

quota.py mark ID DIR        give a tree a project ID, which new files inherit
quota.py show PATH          a file's project ID
quota.py move ID PATH       try to give one file another ID (what a project might try)
quota.py limit ID MIB INODES MOUNT
quota.py use ID MOUNT       bytes, limit, inodes, limit
quota.py enforce MOUNT      make ext4 hold to the limits, which it only counts for otherwise
quota.py fill PATH MIB      write until done or refused, and say how much there is
"""
import ctypes, errno, fcntl, os, stat, struct, sys

GET, SET = 0x801C581F, 0x401C5820  # FS_IOC_FSGETXATTR, FS_IOC_FSSETXATTR
FSXATTR = "IIIII8s"  # xflags, extsize, nextents, projid, cowextsize, pad
INHERIT = 0x200  # FS_XFLAG_PROJINHERIT
PRJQUOTA = 2
Q_QUOTAON, Q_GETQUOTA, Q_SETQUOTA = 0x800002, 0x800007, 0x800008
DQBLK = "QQQQQQQQI4x"
libc = ctypes.CDLL(None, use_errno=True)


def attributes(path):
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    try:
        return fd, list(struct.unpack(FSXATTR, fcntl.ioctl(fd, GET, bytes(28))))
    except OSError:
        os.close(fd)
        raise


def mark(path, ident, inherit):
    fd, a = attributes(path)
    a[3] = ident
    a[0] = a[0] | INHERIT if inherit else a[0] & ~INHERIT
    try:
        fcntl.ioctl(fd, SET, struct.pack(FSXATTR, *a))
    finally:
        os.close(fd)


def quotactl(cmd, ident, mount, buf):
    dev = os.stat(mount).st_dev
    for line in open("/proc/self/mountinfo"):
        f = line.split()
        if f[4] == mount or f[2] == f"{os.major(dev)}:{os.minor(dev)}":
            src = f[f.index("-") + 2]
            if src.startswith("/dev/") and src != "/dev/root":
                break
    else:
        src = f"/dev/block/{os.major(dev)}:{os.minor(dev)}"
    if libc.quotactl(ctypes.c_int(cmd << 8 | PRJQUOTA).value, os.fsencode(os.path.realpath(src)), ident, buf) != 0:
        e = ctypes.get_errno()
        raise OSError(e, f"{os.strerror(e)} ({errno.errorcode.get(e)}) on {src}")


what, args = sys.argv[1], sys.argv[2:]
if what == "mark":
    n = skipped = 0
    ident, top = int(args[0]), args[1]
    mark(top, ident, True)
    for root, dirs, files in os.walk(top):
        for name in dirs + files:
            p = os.path.join(root, name)
            mode = os.lstat(p).st_mode
            if stat.S_ISDIR(mode) or stat.S_ISREG(mode):
                mark(p, ident, stat.S_ISDIR(mode))
                n += 1
            else:
                skipped += 1  # links, sockets and pipes cannot be opened for this
    print(f"{n} files and folders, {skipped} others left")
elif what == "show":
    fd, a = attributes(args[0])
    print(a[3], "inherits" if a[0] & INHERIT else "")
elif what == "move":
    mark(args[1], int(args[0]), False)
    print("moved")
elif what == "limit":
    ident, mib, inodes, mount = int(args[0]), int(args[1]), int(args[2]), args[3]
    kib = mib * 1024
    quotactl(Q_SETQUOTA, ident, mount, struct.pack(DQBLK, kib, 0, 0, inodes, 0, 0, 0, 0, 5))
elif what == "use":
    buf = ctypes.create_string_buffer(struct.calcsize(DQBLK))
    quotactl(Q_GETQUOTA, int(args[0]), args[1], buf)
    hard, _, used, ihard, _, iused, *_ = struct.unpack(DQBLK, buf.raw)
    print(f"{used // 1048576} MiB of {hard // 1024}, {iused} files of {ihard}")
elif what == "enforce":
    quotactl(Q_QUOTAON, 4, args[0], b"")  # 4 is QFMT_VFS_V1; the path is not used
    print("on")
elif what == "fill":
    done = 0
    block = os.urandom(1 << 20)
    try:
        with open(args[0], "wb", buffering=0) as f:
            for _ in range(int(args[1])):
                done += f.write(block)
            os.fsync(f.fileno())
        print(f"wrote {done >> 20} MiB")
    except OSError as e:
        print(f"stopped after {done >> 20} MiB: {e.strerror}")
else:
    sys.exit(__doc__)
