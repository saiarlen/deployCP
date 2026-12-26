# Ubuntu ARM64 ships a unified EFI image containing a zstd Linux EFI stub.
import struct
import subprocess
import sys
from pathlib import Path

def extract(image):
    pe = struct.unpack_from("<I", image, 60)[0]
    assert image[pe:pe+4] == b"PE\0\0"
    count = struct.unpack_from("<H", image, pe+6)[0]
    table = pe + 24 + struct.unpack_from("<H", image, pe+20)[0]
    for i in range(count):
        name, _, _, size, offset = struct.unpack_from("<8s4I", image, table+i*40)
        if name.rstrip(b"\0") == b".linux":
            stub = image[offset:offset+size]
            assert stub[4:8] == b"zimg" and stub[24:28] == b"zstd"
            start, length = struct.unpack_from("<II", stub, 8)
            return stub[start:start+length]
    raise ValueError("No kernel in image")

kernel = subprocess.check_output(["zstd", "-dq"], input=extract(Path(sys.argv[1]).read_bytes()))
assert kernel[56:60] == b"ARM\x64"
Path(sys.argv[2]).write_bytes(kernel)

