"""Tiny TCP echo server for the GPU-job-to-CPU-job reachability check.
Writes host:port to the given file, answers each connection with its own
hostname, and exits after the first client or 30 minutes."""
import socket, sys, time

path = sys.argv[1]
s = socket.socket()
s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
s.bind(("0.0.0.0", 0))
s.listen(4)
s.settimeout(1800)
host = socket.gethostname()
with open(path + ".tmp", "w") as f:
    f.write(f"{host}:{s.getsockname()[1]}\n")
import os
os.replace(path + ".tmp", path)
try:
    c, addr = s.accept()
    c.sendall(host.encode())
    c.close()
except socket.timeout:
    pass
