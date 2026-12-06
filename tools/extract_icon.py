"""从 QSICK.exe 里取出图标，写成 .ico 与 .png。

不引第三方库：Windows 的 FindResource/LoadResource 用 ctypes 就能调，图标在 exe 里
是 RT_GROUP_ICON（14）+ 若干 RT_ICON（3），按 ICO 格式重新拼一份即可。

输出：
  manager/assets/qsick.ico   —— 多尺寸，给 exe 图标 / 安装包用
  manager/assets/qsick.png   —— 最大尺寸，给窗口 SetIcon 用
"""

from __future__ import annotations

import ctypes
import ctypes.wintypes as wt
import pathlib
import struct

EXE = pathlib.Path(r"D:\projects\QSICK\dist\QSICK-1.0\QSICK.exe")
OUT = pathlib.Path(r"D:\projects\QSICK\manager\assets")

LOAD_LIBRARY_AS_DATAFILE = 0x00000002
RT_ICON = 3
RT_GROUP_ICON = 14

kernel32 = ctypes.WinDLL("kernel32", use_last_error=True)
kernel32.LoadLibraryExW.restype = wt.HMODULE
kernel32.LoadLibraryExW.argtypes = [wt.LPCWSTR, wt.HANDLE, wt.DWORD]
kernel32.FindResourceW.restype = wt.HANDLE
kernel32.FindResourceW.argtypes = [wt.HMODULE, wt.LPCWSTR, wt.LPCWSTR]
kernel32.LoadResource.restype = wt.HANDLE
kernel32.LoadResource.argtypes = [wt.HMODULE, wt.HANDLE]
kernel32.SizeofResource.restype = wt.DWORD
kernel32.SizeofResource.argtypes = [wt.HMODULE, wt.HANDLE]
kernel32.LockResource.restype = ctypes.c_void_p
kernel32.LockResource.argtypes = [wt.HANDLE]


def make_int_resource(value: int) -> wt.LPCWSTR:
    return wt.LPCWSTR(value)


def resource(module: wt.HMODULE, kind: int, name: int) -> bytes:
    handle = kernel32.FindResourceW(module, make_int_resource(name), make_int_resource(kind))
    if not handle:
        raise ctypes.WinError()
    size = kernel32.SizeofResource(module, handle)
    pointer = kernel32.LockResource(kernel32.LoadResource(module, handle))
    return ctypes.string_at(pointer, size)


def main() -> int:
    module = kernel32.LoadLibraryExW(str(EXE), None, LOAD_LIBRARY_AS_DATAFILE)
    if not module:
        raise SystemExit("LoadLibraryEx 失败：%s" % ctypes.WinError())

    group = resource(module, RT_GROUP_ICON, 1)
    reserved, kind, count = struct.unpack_from("<HHH", group, 0)
    if (reserved, kind) != (0, 1):
        raise SystemExit("RT_GROUP_ICON 头不对")

    entries = []
    offset = 6
    for _ in range(count):
        width, height, colors, res, planes, bpp, size, ident = struct.unpack_from("<BBBBHHIH", group, offset)
        offset += 14
        image = resource(module, RT_ICON, ident)
        entries.append({
            "width": width or 256, "height": height or 256, "colors": colors,
            "planes": planes, "bpp": bpp, "data": image, "ident": ident,
        })

    # ICO 文件：6 字节头 + 16 字节/条 + 图像数据。
    entries.sort(key=lambda item: (item["width"], item["bpp"]))
    header = struct.pack("<HHH", 0, 1, len(entries))
    directory = b""
    payload = b""
    data_offset = 6 + 16 * len(entries)
    for item in entries:
        directory += struct.pack(
            "<BBBBHHII",
            item["width"] if item["width"] < 256 else 0,
            item["height"] if item["height"] < 256 else 0,
            item["colors"], 0, item["planes"], item["bpp"],
            len(item["data"]), data_offset + len(payload),
        )
        payload += item["data"]

    OUT.mkdir(parents=True, exist_ok=True)
    ico = OUT / "qsick.ico"
    ico.write_bytes(header + directory + payload)
    print(f"  ico: {ico}  {ico.stat().st_size} 字节  尺寸: {[item['width'] for item in entries]}")

    # 最大的一帧给窗口用：PNG 压缩的直接存；BMP 的用 Pillow 转。
    largest = max(entries, key=lambda item: item["width"])
    png = OUT / "qsick.png"
    if largest["data"][:8] == b"\x89PNG\r\n\x1a\n":
        png.write_bytes(largest["data"])
    else:
        from PIL import Image

        image = Image.open(ico)
        image.size = (largest["width"], largest["height"])
        image.load()
        image.save(png)
    print(f"  png: {png}  {png.stat().st_size} 字节  {png and ''}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
