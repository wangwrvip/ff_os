#!/usr/bin/env python3
"""菜单程序 menuconfig.py 的伪终端冒烟。

在伪终端里启动与 `make menuconfig` 相同的命令，模拟按键进入「内置应用」子菜单、取消第二个应用并保存，
然后核对保存出来的 .config：证明菜单能被自动驱动，并且保存的结果与界面上的选择一致。

用法：python3 tests/kconfig_menu_smoke.py
退出码：0 通过；1 断言失败或超时（把最后收到的界面文本打到标准错误）。

按键说明（终端类型 xterm-256color）：
- 回车：进入光标所在的子菜单；
- ESC O B：方向键「下」；注意不能用 ESC [ B，在这个终端类型下它会被当成 ESC 键，而 ESC 在顶层菜单就是退出；
- 空格：切换勾选；
- q：退出，随后弹出「Save configuration?」；
- y：确认保存到 KCONFIG_CONFIG 指定的文件。
"""
import fcntl
import json
import os
import pty
import re
import select
import shutil
import signal
import struct
import sys
import tempfile
import termios
import time

# 仓库根：本文件位于 <仓库根>/tests/。
REPO_ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
# 仓库根的 Kconfig、清单与菜单程序。
KCONFIG = os.path.join(REPO_ROOT, "Kconfig")
MANIFEST = os.path.join(REPO_ROOT, "internal", "internalapps", "apps.json")
MENUCONFIG = os.path.join(REPO_ROOT, "tools", "kconfig", "menuconfig.py")
# 整个冒烟的总时限（秒）；超过即判定失败，避免卡死。
TOTAL_TIMEOUT = 40

# 终端控制序列：CSI 序列、字符集切换与单字符转义。去掉它们之后剩下界面上的可见文字。
_CSI = re.compile(r"\x1b\[[0-9;?]*[ -/]*[@-~]")
_CHARSET = re.compile(r"\x1b[()][A-Z0-9]")
_ESC = re.compile(r"\x1b[=>78DEHMNOPQRSTUVWXYZ\[\\\]^_]")


def visible(raw):
    """把终端输出里的控制序列去掉，返回用「 | 」连接的可见文字。

    用途：断言界面上出现了哪些文字。
    参数：raw — 从伪终端读到的原始字节。
    返回：可见文字拼成的一行。
    错误：无。
    注意：无法解码的字节替换成替换字符，不抛异常。
    """
    text = _CSI.sub("\n", _ESC.sub("", _CHARSET.sub("", raw.decode("utf-8", "replace"))))
    return " | ".join(part.strip() for part in text.split("\n") if part.strip())


class Terminal:
    """伪终端的一端：发送按键，并累积读到的界面文字。

    界面重绘的输出在按键之后很快就会画完，所以不能「按一个键读一次、检查时再重新读」；
    这里把读到的字节全部累积起来，每次检查都针对累计的可见文字。
    """

    def __init__(self, fd):
        """保存伪终端的主设备文件描述符，并把累计输出清空。"""
        self.fd = fd
        self.raw = b""
        self.text = ""

    def pump(self, seconds):
        """在给定时间内持续读取输出并累计。

        用途：等待界面重绘、收取输出。
        参数：seconds — 最多读取多少秒。
        返回：当前的累计可见文字。
        错误：无。
        注意：对端关闭时正常返回。
        """
        end = time.time() + seconds
        while time.time() < end:
            ready, _, _ = select.select([self.fd], [], [], 0.2)
            if not ready:
                continue
            try:
                data = os.read(self.fd, 65536)
            except OSError:
                break
            if not data:
                break
            self.raw += data
            self.text = visible(self.raw)
        return self.text

    def wait(self, needles, timeout):
        """等到界面上同时出现全部 needles。

        用途：等待某一步的界面出现，而不是靠固定的睡眠时间。
        参数：needles — 必须出现的文字列表；timeout — 最多等待多少秒。
        返回：当前的累计可见文字。
        错误：超时仍未全部出现时抛 AssertionError，信息里带上已有的界面文字。
        注意：无。
        """
        end = time.time() + timeout
        while time.time() < end:
            if all(needle in self.text for needle in needles):
                return self.text
            self.pump(0.2)
        if all(needle in self.text for needle in needles):
            return self.text
        raise AssertionError(
            "等待界面出现 %r 超时；已收到的界面文字：%s" % (needles, self.text[:600])
        )

    def press(self, key):
        """发送一个按键并等待界面处理完。

        用途：按固定节奏驱动菜单。
        参数：key — 按键的原始字节。
        返回：无。
        错误：无。
        注意：等待时间略长于一次界面重绘所需的时间。
        """
        os.write(self.fd, key)
        self.pump(0.4)


def symbol_name(app_id):
    """把应用 ID 换成 Kconfig 符号名（与 ffos_config.id_to_symbol 相同的规则）。"""
    return "APP_" + app_id.upper().replace("-", "_")


def run():
    """执行一次冒烟；成功返回 0，失败抛出异常。"""
    with open(MANIFEST, encoding="utf-8") as f:
        apps = json.load(f)
    titles = [app["title"] for app in apps]
    started = time.time()

    def budget():
        """返回剩余的总时限（秒）；用尽时抛 AssertionError。"""
        left = TOTAL_TIMEOUT - (time.time() - started)
        if left <= 0:
            raise AssertionError("冒烟总时长超过 %d 秒" % TOTAL_TIMEOUT)
        return left

    work = tempfile.mkdtemp(prefix="ffos-menuconfig-smoke-")
    config = os.path.join(work, ".config")
    pid, fd = pty.fork()
    if pid == 0:  # 子进程：设置终端尺寸与环境后，执行与 make menuconfig 相同的命令
        try:
            fcntl.ioctl(0, termios.TIOCSWINSZ, struct.pack("HHHH", 32, 110, 0, 0))
            os.environ.update(
                TERM="xterm-256color", LANG="C.UTF-8", PYTHONIOENCODING="utf-8", KCONFIG_CONFIG=config
            )
            os.chdir(work)
            os.execvp(sys.executable, [sys.executable, MENUCONFIG, KCONFIG])
        except Exception:
            os._exit(127)
    term = Terminal(fd)
    try:
        term.wait(["ffos 构建配置", "内置应用", "[Q] Quit"], budget())
        term.press(b"\r")  # 进入「内置应用」子菜单
        term.wait(titles, budget())
        # 还没有 .config，全部应用都显示为已勾选。
        assert term.text.count("[*]") >= len(titles), "子菜单应把全部应用显示为已勾选：" + term.text[:400]
        term.press(b"\x1bOB")  # 下箭头：光标移到第二个应用
        term.press(b" ")  # 空格：取消勾选
        term.press(b"q")  # 退出：弹出保存确认
        term.wait(["Save configuration"], budget())
        term.press(b"y")  # 确认保存
        term.wait(["Configuration saved"], budget())

        status = None
        deadline = time.time() + 10
        while time.time() < deadline:
            done, st = os.waitpid(pid, os.WNOHANG)
            if done:
                status = st
                break
            term.pump(0.2)
        assert status is not None, "保存后菜单进程没有退出"
        assert os.WIFEXITED(status) and os.WEXITSTATUS(status) == 0, "菜单进程的退出状态异常：%r" % status

        with open(config, encoding="utf-8") as f:
            body = f.read()
        # 第二个应用被关闭，其余全部启用。
        assert "# CONFIG_%s is not set" % symbol_name(apps[1]["id"]) in body, "第二个应用应被关闭：\n" + body
        for app in apps[:1] + apps[2:]:
            assert "CONFIG_%s=y" % symbol_name(app["id"]) in body, "应用 %s 应保持启用：\n%s" % (app["id"], body)
        print("menuconfig 冒烟通过：取消「%s」并保存，其余 %d 个应用保持启用" % (apps[1]["title"], len(apps) - 1))
        return 0
    except AssertionError as err:
        sys.stderr.write("menuconfig 冒烟失败：%s\n" % err)
        return 1
    finally:
        # 无论成功失败都不留下孤儿进程与临时目录。
        try:
            os.kill(pid, signal.SIGKILL)
        except OSError:
            pass
        try:
            os.waitpid(pid, 0)
        except OSError:
            pass
        try:
            os.close(fd)
        except OSError:
            pass
        shutil.rmtree(work, ignore_errors=True)


if __name__ == "__main__":
    sys.exit(run())
