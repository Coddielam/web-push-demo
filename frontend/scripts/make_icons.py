#!/usr/bin/env python3
"""Draw the Push Lab icons. No third-party image library required."""

import math
import struct
import zlib
from pathlib import Path

OUT = Path(__file__).resolve().parents[1] / "public" / "icons"


def chunk(tag: bytes, data: bytes) -> bytes:
    return struct.pack(">I", len(data)) + tag + data + struct.pack(">I", zlib.crc32(tag + data) & 0xFFFFFFFF)


def write_png(path: Path, width: int, height: int, pixel) -> None:
    raw = bytearray()
    for y in range(height):
        raw.append(0)
        for x in range(width):
            raw.extend(pixel(x, y))
    png = b"\x89PNG\r\n\x1a\n"
    png += chunk(b"IHDR", struct.pack(">IIBBBBB", width, height, 8, 6, 0, 0, 0))
    png += chunk(b"IDAT", zlib.compress(bytes(raw), 9))
    png += chunk(b"IEND", b"")
    path.write_bytes(png)


def sample(width: int, height: int, painter, samples: int = 4):
    def pixel(x: int, y: int):
        acc = [0, 0, 0, 0]
        for sy in range(samples):
            for sx in range(samples):
                color = painter(
                    x + (sx + 0.5) / samples,
                    y + (sy + 0.5) / samples,
                    width,
                    height,
                )
                for i, channel in enumerate(color):
                    acc[i] += channel
        count = samples * samples
        return tuple(channel // count for channel in acc)

    return pixel


def mark(x: float, y: float, width: int, height: int, maskable: bool):
    nx = (x / width) * 2 - 1
    ny = (y / height) * 2 - 1
    background = (16, 22, 18, 255)
    cream = (239, 232, 214, 255)
    amber = (240, 162, 2, 255)
    main_r = 0.40 if maskable else 0.52
    badge_r = 0.18 if maskable else 0.22
    if math.hypot(nx - 0.30, ny + 0.30) <= badge_r:
        return amber
    if math.hypot(nx + 0.06, ny + 0.02) <= main_r:
        return cream
    return background


def badge(x: float, y: float, width: int, height: int):
    nx = (x / width) * 2 - 1
    ny = (y / height) * 2 - 1
    if math.hypot(nx, ny) <= 0.72:
        return (255, 255, 255, 255)
    return (0, 0, 0, 0)


def main() -> None:
    OUT.mkdir(parents=True, exist_ok=True)
    icons = {
        "icon-192.png": (192, False),
        "icon-512.png": (512, False),
        "icon-512-maskable.png": (512, True),
        "apple-touch-icon.png": (180, False),
        "favicon-32.png": (32, False),
    }
    for name, (size, maskable) in icons.items():
        write_png(
            OUT / name,
            size,
            size,
            sample(size, size, lambda x, y, w, h, maskable=maskable: mark(x, y, w, h, maskable)),
        )
    write_png(OUT / "badge-72.png", 72, 72, sample(72, 72, lambda x, y, w, h: badge(x, y, w, h)))


if __name__ == "__main__":
    main()
