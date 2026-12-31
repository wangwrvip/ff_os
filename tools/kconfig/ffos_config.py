#!/usr/bin/env python3
"""ffos 构建配置脚本：读取 Kconfig 与 .config，为 Makefile 提供启用的内置应用。

用法（在仓库根执行）：

    python3 tools/kconfig/ffos_config.py apps      输出启用的内置应用 ID（逗号分隔）；没有 .config 时输出空串
    python3 tools/kconfig/ffos_config.py source    输出选择来源：config（存在 .config）或 default
    python3 tools/kconfig/ffos_config.py show      打印每个内置应用是否启用及选择来源
    python3 tools/kconfig/ffos_config.py check     校验 Kconfig 与 apps.json 一致；存在 .config 时一并校验它
    python3 tools/kconfig/ffos_config.py olddefconfig  用 Kconfig 的默认值补全 .config 中缺失的条目

约定：
- Kconfig 在仓库根；每个内置应用一个 bool 符号，名字为 APP_<ID 的大写形式，ID 里的 - 换成 _。
- .config 默认在仓库根；环境变量 KCONFIG_CONFIG 可以指定别的路径（kconfiglib 的标准约定）。
- 仓库根按本脚本自身的位置推算，不依赖当前目录。
- 解析 Kconfig 或加载 .config 时 kconfiglib 产生的任何警告都当作错误：
  kconfiglib 对无法识别的配置行、引用了不存在的符号等情况只发警告，静默接受会让半损坏的配置被当成合法。

只依赖标准库与同目录的 kconfiglib.py，不需要安装任何包。
"""
from __future__ import annotations

import json
import os
import sys

# kconfiglib 与本脚本同目录；把它加入模块搜索路径，避免依赖安装位置。
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

import kconfiglib  # noqa: E402（上面的 sys.path 调整必须先于导入）

# Kconfig 中内置应用符号的统一前缀；去掉前缀并做大小写与连字符转换即得到应用 ID。
APP_PREFIX = "APP_"

# 仓库根：本文件位于 <仓库根>/tools/kconfig/。
REPO_ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
# 仓库根的 Kconfig 文件。
KCONFIG_FILE = os.path.join(REPO_ROOT, "Kconfig")
# 内置应用清单（图标、视图、窗口尺寸等元数据），与 Kconfig 一起接受一致性检查。
MANIFEST_FILE = os.path.join(REPO_ROOT, "internal", "internalapps", "apps.json")

# 命令用法；参数不认识时输出。
USAGE = """用法：python3 tools/kconfig/ffos_config.py <子命令>

子命令：
  apps          输出启用的内置应用 ID（逗号分隔，顺序同 Kconfig）；没有 .config 时输出空串
  source        输出选择来源：config（存在 .config）或 default
  show          打印每个内置应用是否启用及选择来源
  check         校验 Kconfig 与 apps.json 一致；存在 .config 时一并校验它
  olddefconfig  用 Kconfig 的默认值补全 .config 中缺失的条目
"""


class ConfigError(Exception):
    """配置或清单有误。信息直接给使用者看，由命令行入口打印到标准错误。"""


def symbol_to_id(name):
    """把 Kconfig 符号名转换成内置应用 ID。

    用途：APP_RESOURCE_MANAGER -> resource-manager。
    参数：name — Kconfig 符号名，形如 APP_<大写字母、数字、下划线>，不能为空。
    返回：对应的内置应用 ID。
    错误：无。
    注意：应用 ID 不含下划线（只允许小写字母、数字、连字符），所以这个转换与 id_to_symbol 互为逆运算。
    """
    return name[len(APP_PREFIX):].lower().replace("_", "-")


def id_to_symbol(app_id):
    """把内置应用 ID 转换成 Kconfig 符号名。

    用途：resource-manager -> APP_RESOURCE_MANAGER。
    参数：app_id — 内置应用 ID，不能为空。
    返回：对应的 Kconfig 符号名。
    错误：无。
    注意：与 symbol_to_id 互为逆运算。
    """
    return APP_PREFIX + app_id.upper().replace("-", "_")


def config_path():
    """返回 .config 的路径。

    用途：决定读取哪个配置文件。
    参数：无。
    返回：环境变量 KCONFIG_CONFIG 的值；未设置或为空时是仓库根的 .config。
    错误：无。
    注意：kconfiglib 的 menuconfig.py 用同一个环境变量，两边读写的是同一个文件。
    """
    return os.environ.get("KCONFIG_CONFIG") or os.path.join(REPO_ROOT, ".config")


def _raise_warnings(kconf):
    """kconfiglib 累计的警告非空时转成 ConfigError。

    用途：把「只发警告不报错」的情况升级为失败。
    参数：kconf — Kconfig 对象。
    返回：无。
    错误：有警告时抛 ConfigError，信息为逐行的警告原文。
    注意：kconf.warnings 是累计列表；本函数只在整个加载流程结束、尚未抛过错时才会被再次调用。
    """
    if kconf.warnings:
        raise ConfigError("\n".join(kconf.warnings))


def load_kconfig(kconfig_file, config_file=None):
    """解析 Kconfig，并按需加载 .config。

    用途：得到一个可查询符号取值的 Kconfig 对象。
    参数：kconfig_file — Kconfig 文件路径，必须存在；config_file — .config 路径，
          为 None 或文件不存在时不加载（全部符号取 Kconfig 的默认值）。
    返回：kconfiglib.Kconfig 对象。
    错误：Kconfig 语法错误、文件无法读取、或解析与加载期间产生任何警告时抛 ConfigError。
    注意：不修改任何文件。
    """
    try:
        kconf = kconfiglib.Kconfig(kconfig_file, warn_to_stderr=False)
    except (kconfiglib.KconfigError, OSError) as err:
        raise ConfigError(str(err))
    # 解析 Kconfig 时的警告（例如 depends on 引用了未定义的符号）同样视为错误；
    # 走到这里说明列表为空，之后列表里只会有加载 .config 产生的警告。
    _raise_warnings(kconf)
    # .config 里引用了 Kconfig 中不存在的符号（例如应用被移除或改名后留下的旧配置）时，
    # kconfiglib 默认静默忽略；打开这个开关让它发出警告，随后被当作错误处理。
    kconf.warn_assign_undef = True
    if config_file is not None and os.path.exists(config_file):
        try:
            kconf.load_config(config_file)
        except (kconfiglib.KconfigError, OSError) as err:
            raise ConfigError(str(err))
        _raise_warnings(kconf)
    return kconf


def enabled_apps(kconf):
    """返回已启用的内置应用 ID，顺序同 Kconfig 中的定义顺序。

    用途：为 Makefile 提供选择串。
    参数：kconf — 已加载配置的 Kconfig 对象。
    返回：取值为 y 的 APP_ 前缀符号对应的 ID 列表。
    错误：一个应用都没有启用时抛 ConfigError。
    注意：空的选择串在 Makefile 与后端里等于「默认全部」，所以全部关闭必须报错，
          否则会在使用者明确取消全部应用时编出一个全量版本。
    """
    ids = [
        symbol_to_id(sym.name)
        for sym in kconf.unique_defined_syms
        if sym.name.startswith(APP_PREFIX) and sym.str_value == "y"
    ]
    if not ids:
        raise ConfigError(
            "至少选择一个内置应用：请在 make menuconfig 里勾选需要的应用。"
            "全部取消是不允许的，因为「空的选择」会被当成默认全部。"
        )
    return ids


def _app_symbols(kconf):
    """返回 Kconfig 中代表内置应用的符号，按定义顺序。

    用途：把「APP_ 前缀的符号」这一判断收到一处。
    参数：kconf — Kconfig 对象。
    返回：符号列表。
    错误：无。
    注意：只看名字前缀；Kconfig 里将来加入别的编译期开关时，只要不用 APP_ 前缀就不会被当成应用。
    """
    return [sym for sym in kconf.unique_defined_syms if sym.name.startswith(APP_PREFIX)]


def _symbol_title(sym):
    """返回符号的提示文字（即菜单里显示的名称）；没有提示时返回空串。

    用途：与 apps.json 的 title 比较。
    参数：sym — 符号。
    返回：提示文字。
    错误：无。
    注意：取第一个带提示的节点。
    """
    return next((node.prompt[0] for node in sym.nodes if node.prompt), "")


def check_manifest(kconfig_file, manifest_file):
    """检查 Kconfig 与 apps.json 是否一致。

    用途：Kconfig 管菜单与默认值，apps.json 管元数据；两处都要登记每个内置应用，
          任何一处漏改都会让菜单、桌面或构建裁剪对不上。
    参数：kconfig_file — Kconfig 文件路径；manifest_file — apps.json 路径。两者都必须存在。
    返回：无。
    错误：下列任一情况抛 ConfigError，信息指明是哪一项：
          - 一边有、另一边没有的应用；
          - 顺序不同（顺序即桌面顺序）；
          - 同一应用的提示文字与 title 不同；
          - 符号不是 bool，或默认值不是 y（没有 .config 时应编入全部应用）。
    注意：自行解析 Kconfig 且不加载 .config，所以「默认值」不受本地选择影响；不修改任何文件。
    """
    kconf = load_kconfig(kconfig_file)
    kconfig_entries = []
    for sym in _app_symbols(kconf):
        app_id = symbol_to_id(sym.name)
        # 报错时同时给出应用 ID（对应 apps.json）与符号名（对应要去修改的 Kconfig）。
        if sym.orig_type is not kconfiglib.BOOL:
            raise ConfigError(
                "Kconfig 中的内置应用 %s（%s）必须是 bool（当前不是）" % (app_id, sym.name)
            )
        # 这个对象没有加载 .config，取值就是 Kconfig 的默认值。
        if sym.str_value != "y":
            raise ConfigError(
                "Kconfig 中的内置应用 %s（%s）默认值必须是 y（当前为 %r）：没有 .config 时应编入全部内置应用"
                % (app_id, sym.name, sym.str_value)
            )
        kconfig_entries.append((app_id, _symbol_title(sym)))

    try:
        with open(manifest_file, encoding="utf-8") as f:
            manifest = json.load(f)
    except (OSError, ValueError) as err:
        raise ConfigError("无法读取内置应用清单 %s：%s" % (manifest_file, err))

    kconfig_ids = [app_id for app_id, _ in kconfig_entries]
    manifest_ids = [entry.get("id") for entry in manifest]
    missing = [app_id for app_id in manifest_ids if app_id not in kconfig_ids]
    extra = [app_id for app_id in kconfig_ids if app_id not in manifest_ids]
    if missing or extra:
        raise ConfigError(
            "Kconfig 与 apps.json 的内置应用不一致：Kconfig 缺少 %s；Kconfig 多出 %s"
            % (missing or "无", extra or "无")
        )
    if kconfig_ids != manifest_ids:
        raise ConfigError(
            "Kconfig 与 apps.json 的内置应用顺序不一致：Kconfig 为 %s；apps.json 为 %s"
            % (kconfig_ids, manifest_ids)
        )
    for (app_id, kconfig_title), entry in zip(kconfig_entries, manifest):
        if kconfig_title != entry.get("title"):
            raise ConfigError(
                "内置应用 %s 的名称不一致：Kconfig 为 %r；apps.json 为 %r"
                % (app_id, kconfig_title, entry.get("title"))
            )


def fill_defaults(kconfig_file, config_file):
    """用 Kconfig 的默认值补全 .config 中缺失的条目并写回。

    用途：新增应用或修改 Kconfig 之后，让旧的 .config 包含全部条目（缺失的取默认值）。
    参数：kconfig_file — Kconfig 文件路径；config_file — .config 路径，必须已经存在。
    返回：加载并补全后的 Kconfig 对象。
    错误：.config 不存在，或解析 Kconfig、加载 .config 时有警告，抛 ConfigError。
    注意：会覆盖 .config；kconfiglib 在覆盖前把原文件保存为 .config.old（不存在旧文件时不生成备份）。
    """
    if not os.path.exists(config_file):
        raise ConfigError("没有 .config（%s）：先执行 make menuconfig 保存一份配置" % config_file)
    kconf = load_kconfig(kconfig_file, config_file)
    try:
        kconf.write_config(config_file)
    except (kconfiglib.KconfigError, OSError) as err:
        raise ConfigError(str(err))
    return kconf


def main(argv=None, stdout=None, stderr=None, kconfig_file=None, manifest_file=None):
    """命令行入口。

    用途：按子命令输出结果。
    参数：argv — 参数列表（不含程序名）；为 None 时取 sys.argv[1:]。
          stdout / stderr — 输出流；为 None 时用 sys.stdout / sys.stderr（测试可注入）。
          kconfig_file / manifest_file — Kconfig 与清单的路径；为 None 时用仓库根的真实文件（测试可注入）。
    返回：退出码，0 成功，1 配置有误，2 参数不认识。
    错误：不抛出；配置错误打印到标准错误并返回 1。
    注意：标准输出只放给 Makefile 读取的结果，提示信息一律走标准错误。
          .config 存在时，apps 与 show 都会先检查 Kconfig 与清单一致：答复「构建会检查两处一致」的承诺，
          清单与 Kconfig 不一致时构建直接失败，而不是静默少编一个应用；没有 .config 时 apps 不检查、
          不调用脚本（构建按默认全量走，不读清单）。show 无论有没有 .config 都先检查 Kconfig 与清单一致，
          因此可单用 `make config-show` 做两处一致性的自检；check 同样始终检查。
    """
    args = sys.argv[1:] if argv is None else list(argv)
    out = sys.stdout if stdout is None else stdout
    err = sys.stderr if stderr is None else stderr
    kconfig_path = KCONFIG_FILE if kconfig_file is None else kconfig_file
    manifest_path = MANIFEST_FILE if manifest_file is None else manifest_file
    try:
        if args == ["apps"]:
            cfg = config_path()
            if not os.path.exists(cfg):
                # 没有 .config：输出空串，Makefile 据此不注入选择（默认全部）。
                out.write("\n")
                return 0
            check_manifest(kconfig_path, manifest_path)
            out.write(",".join(enabled_apps(load_kconfig(kconfig_path, cfg))) + "\n")
            return 0
        if args == ["source"]:
            out.write("config\n" if os.path.exists(config_path()) else "default\n")
            return 0
        if args == ["check"]:
            # 清单一致性总是检查；.config 存在时再检查它能否无警告地加载。
            check_manifest(kconfig_path, manifest_path)
            cfg = config_path()
            if os.path.exists(cfg):
                load_kconfig(kconfig_path, cfg)
            return 0
        if args == ["olddefconfig"]:
            cfg = config_path()
            fill_defaults(kconfig_path, cfg)
            out.write("已用 Kconfig 的默认值补全 %s\n" % cfg)
            return 0
        if args == ["show"]:
            # show 无条件检查 Kconfig 与清单一致：README/deploy 把它作为无 .config 时的一致性自检入口。
            check_manifest(kconfig_path, manifest_path)
            cfg = config_path()
            has_config = os.path.exists(cfg)
            kconf = load_kconfig(kconfig_path, cfg if has_config else None)
            for sym in _app_symbols(kconf):
                out.write("%s  %s  %s\n" % (symbol_to_id(sym.name), "已启用" if sym.str_value == "y" else "未启用", _symbol_title(sym)))
            # 全部取消时明确说出来：apps 会因此报错，这里照常列出。
            if has_config:
                out.write("选择来源：%s\n" % cfg)
            else:
                out.write("选择来源：没有 .config，按默认全部\n")
            return 0
    except (ConfigError, OSError) as e:
        err.write("ffos_config: %s\n" % e)
        return 1
    err.write(USAGE)
    return 2


if __name__ == "__main__":
    sys.exit(main())
