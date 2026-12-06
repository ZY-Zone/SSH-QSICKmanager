"""实机验证启动/停止/控制台/WebUI：让 manager 拉起已安装的 QSICK。

用 `transport.mode = mock` 的配置，跳过 QQ 客户端门禁（runtime 下载是另一条链路的测试），
这样能在几十秒内验证：启动按钮 → WebUI 端口起来 → 内嵌 WebUI 窗口 → 控制台有输出 → 停止。
"""

from __future__ import annotations

import asyncio
import json
import os
import pathlib
import subprocess
import time
import urllib.request

import websockets

ROOT = pathlib.Path(__file__).resolve().parents[2]
EXE = ROOT / "manager" / "build" / "QSICK-Manager.exe"
INSTALL = ROOT / "temp" / "manager-install"
PORT = 9335
WEBUI = "http://127.0.0.1:5754/"


def write_config() -> None:
    example = json.loads((ROOT / "dist" / "QSICK-1.0" / "qsick.example.json").read_text(encoding="utf-8"))
    example["transport"]["mode"] = "mock"
    # 测试用端口与数据目录，避免碰真实运行中的 QSICK。
    example["webui"]["port"] = 5754
    example["onebot"]["port"] = 3097
    example["data_dir"] = "data"
    (INSTALL / "qsick.json").write_text(json.dumps(example, ensure_ascii=False, indent=2), encoding="utf-8")


def launch() -> subprocess.Popen:
    env = {**os.environ, "WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS": f"--remote-debugging-port={PORT}"}
    return subprocess.Popen([str(EXE)], env=env,
                            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


def targets() -> list[dict]:
    for _ in range(40):
        try:
            with urllib.request.urlopen(f"http://127.0.0.1:{PORT}/json", timeout=1) as response:
                return json.loads(response.read().decode("utf-8"))
        except Exception:
            time.sleep(0.5)
    return []


def webui_up() -> bool:
    try:
        with urllib.request.urlopen(WEBUI, timeout=2) as response:
            body = response.read(2048).decode("utf-8", "replace").lower()
        return response.status == 200 and "qsick" in body
    except Exception:
        return False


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
                return message.get("result", {}).get("result", {}).get("value")


async def main() -> int:
    page = next((item for item in targets() if item.get("type") == "page"), None)
    if page is None:
        print("没有页面目标")
        return 1
    async with websockets.connect(page["webSocketDebuggerUrl"], max_size=64 << 20) as ws:
        cdp = CDP(ws)
        await cdp.call('window.mygo.call("Launcher.SetDir", %s)' % json.dumps(str(INSTALL)))
        print("  启动:", await cdp.call('window.mygo.call("Launcher.Start")'))
        for _ in range(60):
            if webui_up():
                break
            time.sleep(1)
        print("  WebUI 可访问:", webui_up())

        await cdp.call('window.mygo.call("Launcher.OpenWebUI")')
        time.sleep(2)
        pages = targets()
        print("  窗口数:", len(pages), [p.get("url", "")[:40] for p in pages])

        await asyncio.sleep(2)
        lines = await cdp.call('window.mygo.call("Launcher.Console")')
        print("  控制台行数:", len(lines))
        for line in (lines or [])[-6:]:
            print("    |", line[:110])

        await cdp.call('window.mygo.call("Launcher.Stop")')
        time.sleep(3)
        print("  停止后 WebUI:", webui_up())
        return 0


if __name__ == "__main__":
    INSTALL.mkdir(parents=True, exist_ok=True)
    write_config()
    process = launch()
    try:
        raise SystemExit(asyncio.run(main()))
    finally:
        process.terminate()
        try:
            process.wait(timeout=8)
        except subprocess.TimeoutExpired:
            process.kill()
        # 收尾：确保测试用的 QSICK 进程也停了。
        subprocess.run(["taskkill", "/F", "/T", "/PID", str(process.pid)],
                       stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
