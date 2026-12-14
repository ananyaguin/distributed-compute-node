#!/usr/bin/env python3
"""Keep this computer's CPU and memory busy for a demo, on Windows, macOS or Linux.

    python3 stress.py                      # all cores and 1 GB for 60 seconds
    python3 stress.py --cpu 50 --mem 2 --time 120

With SWARM AI installed, `swarm stress` does the same without Python.
"""
import argparse, multiprocessing as mp, os, time

def burn(stop_at):
    x = 1.0
    while time.time() < stop_at:
        for _ in range(100000):
            x = x * 1.0000001 + 1e-9

if __name__ == "__main__":
    ap = argparse.ArgumentParser()
    ap.add_argument("--cpu", type=int, default=100, help="percent of cores to keep busy")
    ap.add_argument("--mem", type=float, default=1, help="GB of memory to fill")
    ap.add_argument("--time", type=int, default=60, help="seconds")
    a = ap.parse_args()
    n = max(1, os.cpu_count() * a.cpu // 100)
    stop_at = time.time() + a.time
    procs = [mp.Process(target=burn, args=(stop_at,), daemon=True) for _ in range(n)]
    for p in procs:
        p.start()
    block = bytearray(int(a.mem * 1024 ** 3))
    for i in range(0, len(block), 4096):  # touch every page so it really takes memory
        block[i] = 1
    print(f"busy: {n} of {os.cpu_count()} cores and {a.mem:g} GB for {a.time} s (Ctrl+C stops it)")
    try:
        for p in procs:
            p.join()
    except KeyboardInterrupt:
        print("stopped")
