"""主界面验收：截图 + 检查 WebUI 是否内嵌（iframe 指向 5754）。

同时确认向导窗口：清空设置时启动，应当出现 /setup 页。
"""

from __future__ import annotations

import asyncio
import base64
import json
import os
import pathlib
import subprocess
import sys
import time
import urllib.request

import websockets

ROOT = pathlib.Path(__file__).resolve().parents[2]
EXE = ROOT / "manager" / "build" / "QSICK-Manager.exe"
SETTINGS = pathlib.Path(os.path.expanduser(r"~\AppData\Roaming\QSICK-Manager\settings.json"))
SHOT = ROOT / "temp" / "manager-main.png"
PORT = 9337


def targets() -> list[dict]:
    for _ in range(40):
        try:
            with urllib.request.urlopen(f"http://127.0.0.1:{PORT}/json", timeout=1) as response:
                return json.loads(response.read().decode("utf-8"))
        except Exception:
            time.sleep(0.5)
    return []


class CDP:
    def __init__(self, ws):
        self.ws = ws
        self.seq = 0

    async def send(self, method: str, params: dict | None = None) -> dict:
        self.seq += 1
        await self.ws.send(json.dumps({"id": self.seq, "method": method, "params": params or {}}))
        while True:
            message = json.loads(await self.ws.recv())
            if message.get("id") == self.seq:
                return message

    async def call(self, expression: str):
        result = await self.send("Runtime.evaluate", {
            "expression": expression, "awaitPromise": True, "returnByValue": True})
        return result.get("result", {}).get("result", {}).get("value")


def launch(with_settings: bool) -> subprocess.Popen:
    if not with_settings and SETTINGS.exists():
        SETTINGS.rename(SETTINGS.with_suffix(".hidden"))
    env = {**os.environ, "WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS": f"--remote-debugging-port={PORT}"}
    return subprocess.Popen([str(EXE)], env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


async def main() -> int:
    pages = targets()
    print("  窗口:", [(p.get("title"), p.get("url", "")[-22:]) for p in pages])
    setup = next((p for p in pages if p.get("url", "").endswith("/setup")), None)
    main_page = next((p for p in pages if p.get("url", "").endswith("/")), None)
    if setup is not None:
        async with websockets.connect(setup["webSocketDebuggerUrl"], max_size=64 << 20) as ws:
            cdp = CDP(ws)
            await cdp.send("Runtime.enable")
            await asyncio.sleep(2)
            title = await cdp.call("document.title")
            steps = await cdp.call("document.querySelectorAll('.step').length")
            print(f"  向导页: title={title} 结点数={steps}")
    if main_page is not None:
        async with websockets.connect(main_page["webSocketDebuggerUrl"], max_size=64 << 20) as ws:
            cdp = CDP(ws)
            await cdp.send("Runtime.enable")
            await cdp.send("Page.enable")
            await asyncio.sleep(3)
            frame = await cdp.call("JSON.stringify({src: document.getElementById('webui-frame')?.src, hidden: document.getElementById('webui-frame')?.hidden})")
            print("  iframe:", frame)
            shot = await cdp.send("Page.captureScreenshot", {"format": "png"})
            data = shot.get("result", {}).get("data")
            if data:
                SHOT.write_bytes(base64.b64decode(data))
                print("  截图:", SHOT, SHOT.stat().st_size)
    return 0


if __name__ == "__main__":
    with_settings = "--fresh" not in sys.argv
    process = launch(with_settings)
    try:
        raise SystemExit(asyncio.run(main()))
    finally:
        process.terminate()
        try:
            process.wait(timeout=8)
        except subprocess.TimeoutExpired:
            process.kill()
        hidden = SETTINGS.with_suffix(".hidden")
        if hidden.exists():
            hidden.rename(SETTINGS)
