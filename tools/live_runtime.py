"""实机验证：通过启动器 IPC 拉取 QQNT 客户端（项目服务器源）。

482 MB 压缩包 → 约 1.1 GB 的 runtime/，下载与解包都要几分钟，所以进度按行打到
stdout，脚本本身只做"发起 + 轮询 + 收尾判定"。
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
INSTALL = ROOT / "temp" / "manager-install"
PORT = 9350


def targets() -> list[dict]:
    for _ in range(60):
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

    async def call(self, expression: str):
        self.seq += 1
        await self.ws.send(json.dumps({
            "id": self.seq, "method": "Runtime.evaluate",
            "params": {"expression": expression, "awaitPromise": True, "returnByValue": True},
        }))
        while True:
            message = json.loads(await self.ws.recv())
            if message.get("id") == self.seq:
                result = message.get("result", {})
                if result.get("exceptionDetails"):
                    raise SystemExit(f"JS 异常: {result['exceptionDetails']}")
                return result.get("result", {}).get("value")


async def main() -> int:
    # WebView2 起来时先有一个 about:blank 目标，页面导航完成才有真正的 URL；
    # 只取一次快照会在导航前抓到空目标（第一版就是这么误报"没有主窗口"的）。
    page = None
    for _ in range(60):
        page = next((item for item in targets() if item.get("type") == "page"
                     and item.get("url", "").endswith("/")), None)
        if page is not None:
            break
        time.sleep(0.5)
    if page is None:
        print("没有主窗口", flush=True)
        return 1
    async with websockets.connect(page["webSocketDebuggerUrl"], max_size=64 << 20) as ws:
        cdp = CDP(ws)
        # 目标 URL 出现不等于页面就绪：mygo 的桥是页面加载后注入的，
        # 太早求值会拿到 `window.mygo === undefined`。
        for _ in range(60):
            if await cdp.call("typeof window.mygo !== 'undefined' && document.readyState === 'complete'"):
                break
            await asyncio.sleep(0.5)
        await cdp.call(f'window.mygo.call("Launcher.SetDir", {json.dumps(str(INSTALL))})')
        source = os.environ.get("QSICK_TEST_RUNTIME_SOURCE", "gh-proxy")
        await cdp.call(
            'window.mygo.call("Launcher.SaveSettings", '
            + json.dumps({"install_dir": str(INSTALL), "qsick_source": "github",
                          "runtime_source": source, "uv_mirror": "tsinghua"}) + ')')
        print("  下载源: " + source, flush=True)
        print("  发起下载", flush=True)
        await cdp.call('window.mygo.call("Launcher.FetchRuntime")')

        deadline = time.time() + 1500
        last = ""
        while time.time() < deadline:
            progress = await cdp.call('window.mygo.call("Launcher.Progress")')
            line = (f"  [{progress['step']}] {progress['label']} "
                    f"{progress['item']*100:.1f}% / 总 {progress['total']*100:.1f}%  {progress['detail']}")
            if line != last:
                print(line, flush=True)
                last = line
            if progress.get("error"):
                print("  失败: " + progress["error"], flush=True)
                return 1
            if progress["step"] == "done" and not progress["running"]:
                break
            await asyncio.sleep(2)

        info = await cdp.call('window.mygo.call("Launcher.Info")')
        print("  runtime:", info["runtime"], flush=True)
        lines = await cdp.call('window.mygo.call("Launcher.Console")')
        print("  控制台尾部:", flush=True)
        for entry in (lines or [])[-8:]:
            print("    | " + entry[:120], flush=True)
        return 0 if info["runtime"]["ready"] else 1


if __name__ == "__main__":
    env = {**os.environ, "WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS": f"--remote-debugging-port={PORT}"}
    process = subprocess.Popen([str(EXE)], env=env,
                               stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    try:
        raise SystemExit(asyncio.run(main()))
    finally:
        process.terminate()
        try:
            process.wait(timeout=8)
        except subprocess.TimeoutExpired:
            process.kill()
        subprocess.run(["taskkill", "/F", "/T", "/PID", str(process.pid)],
                       stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
