"""实机验证：让启动器真的把 QSICK 装进一个临时目录。

走的是真实 IPC（`window.mygo.call`），不是直接调 Go：
只有这样才能同时证明「界面能驱动后端」和「安装流程真的能跑完」。
"""

from __future__ import annotations

import asyncio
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
TARGET = ROOT / "temp" / "manager-install"
PORT = 9334


def launch() -> subprocess.Popen:
    env = {**os.environ, "WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS": f"--remote-debugging-port={PORT}"}
    return subprocess.Popen([str(EXE)], env=env,
                            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


def target():
    for _ in range(40):
        try:
            with urllib.request.urlopen(f"http://127.0.0.1:{PORT}/json", timeout=1) as response:
                pages = json.loads(response.read().decode("utf-8"))
            page = next((item for item in pages if item.get("type") == "page"), None)
            if page:
                return page
        except Exception:
            pass
        time.sleep(0.5)
    raise SystemExit("没有找到 WebView2 页面")


class CDP:
    def __init__(self, ws):
        self.ws = ws
        self.seq = 0

    async def call(self, expression: str, await_promise: bool = True):
        self.seq += 1
        await self.ws.send(json.dumps({
            "id": self.seq,
            "method": "Runtime.evaluate",
            "params": {"expression": expression, "awaitPromise": await_promise, "returnByValue": True},
        }))
        while True:
            message = json.loads(await self.ws.recv())
            if message.get("id") == self.seq:
                result = message.get("result", {}).get("result", {})
                if "exceptionDetails" in message.get("result", {}):
                    raise SystemExit(f"JS 异常: {message['result']['exceptionDetails']}")
                return result.get("value")


async def main() -> int:
    page = target()
    async with websockets.connect(page["webSocketDebuggerUrl"], max_size=64 << 20) as ws:
        cdp = CDP(ws)
        # 目标 URL 出现不等于页面就绪：mygo 的桥是页面加载完成后注入的。
        for _ in range(60):
            if await cdp.call("typeof window.mygo !== 'undefined' && document.readyState === 'complete'"):
                break
            await asyncio.sleep(0.5)
        TARGET.mkdir(parents=True, exist_ok=True)
        await cdp.call(f'window.mygo.call("Launcher.SetDir", {json.dumps(str(TARGET))})')
        print("  安装目录:", TARGET, flush=True)
        await cdp.call('window.mygo.call("Launcher.InstallQSICK")')

        deadline = time.time() + 900
        last = ""
        while time.time() < deadline:
            progress = await cdp.call('window.mygo.call("Launcher.Progress")')
            line = f"  [{progress['step']}] {progress['label']} {progress['item']*100:.0f}% / 总 {progress['total']*100:.0f}%  {progress['detail']}"
            if line != last:
                print(line, flush=True)
                last = line
            if progress.get("error"):
                print("  失败:", progress["error"], flush=True)
                break
            if progress["step"] == "done" and not progress["running"]:
                print("  安装完成", flush=True)
                break
            await asyncio.sleep(1.5)

        exists = (TARGET / "pyproject.toml").is_file() and (TARGET / ".venv").is_dir()
        print("  源码安装（pyproject + .venv）:", exists, flush=True)
        steps = await cdp.call('window.mygo.call("Launcher.Check")')
        print("  检查:", [(step["key"], step["state"], step["detail"]) for step in steps], flush=True)
        info = await cdp.call('window.mygo.call("Launcher.Info")')
        print("  Info.qsick:", info["qsick"], " runtime:", info["runtime"], flush=True)
        return 0 if exists else 1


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
