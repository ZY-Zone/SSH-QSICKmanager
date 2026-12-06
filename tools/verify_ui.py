"""通过 WebView2 的 CDP 验证启动器：IPC 是否可用、页面长什么样。

WebView2 支持 --remote-debugging-port（环境变量 WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS），
所以能像浏览器一样连上去求值、截图。这是唯一能在无人工点击的情况下验证
`window.mygo.call("Launcher.Info")` 真的通了的办法。
"""

from __future__ import annotations

import base64
import json
import pathlib
import subprocess
import sys
import time
import urllib.request

import asyncio
import websockets

ROOT = pathlib.Path(__file__).resolve().parents[2]
EXE = ROOT / "manager" / "build" / "QSICK-Manager.exe"
OUT = ROOT / "temp" / "manager-shot.png"
PORT = 9333


def launch() -> subprocess.Popen:
    env = {
        "WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS": f"--remote-debugging-port={PORT}",
        "PATH": "C:\\Program Files\\Go\\bin;" + __import__("os").environ.get("PATH", ""),
    }
    import os

    return subprocess.Popen([str(EXE)], env={**os.environ, **env},
                            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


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


async def main() -> int:
    pages = targets()
    page = next((item for item in pages if item.get("type") == "page"), None)
    if page is None:
        print("没有找到页面目标:", pages)
        return 1
    print("  页面:", page.get("title"), page.get("url"))
    async with websockets.connect(page["webSocketDebuggerUrl"], max_size=64 * 1024 * 1024) as ws:
        cdp = CDP(ws)
        await cdp.send("Runtime.enable")
        # 等页面脚本跑完首轮 refresh（IPC 是异步的）。
        for _ in range(30):
            result = await cdp.send("Runtime.evaluate", {
                "expression": "document.getElementById('progress-label')?.textContent || ''",
                "returnByValue": True,
            })
            text = result.get("result", {}).get("result", {}).get("value", "")
            if text and text not in ("就绪", ""):
                break
            time.sleep(0.4)

        evaluate = await cdp.send("Runtime.evaluate", {
            "expression": """(async () => {
                try {
                    const info = await window.mygo.call("Launcher.Info");
                    const steps = await window.mygo.call("Launcher.Check");
                    const progress = await window.mygo.call("Launcher.Progress");
                    return JSON.stringify({ ok: true, info, steps: steps.map(s => s.key + ':' + s.state), progress });
                } catch (error) {
                    return JSON.stringify({ ok: false, error: String(error && (error.message || error)) });
                }
            })()""",
            "awaitPromise": True,
            "returnByValue": True,
        })
        print("  IPC:", evaluate.get("result", {}).get("result", {}).get("value"))

        screenshot = await cdp.send("Page.captureScreenshot", {"format": "png"})
        data = screenshot.get("result", {}).get("data")
        if data:
            OUT.parent.mkdir(parents=True, exist_ok=True)
            OUT.write_bytes(base64.b64decode(data))
            print("  截图:", OUT, OUT.stat().st_size, "字节")
    return 0


if __name__ == "__main__":
    process = launch()
    try:
        raise SystemExit(asyncio.run(main()))
    finally:
        process.terminate()
        try:
            process.wait(timeout=8)
        except subprocess.TimeoutExpired:
            process.kill()
