"""ffos_config.py 的单元测试。

覆盖三类行为：
- Kconfig 符号名与应用 ID 的双向映射；
- 读取选择：没有 .config 时的输出、启用顺序、被关闭与缺失的条目、全部关闭与半损坏的配置；
- 仓库的真实文件：Kconfig 默认启用全部应用，tools/kconfig/ 下的第三方文件没有被改动。

运行：python3 -m unittest discover -s tools/kconfig -p 'test_*.py'
"""
import hashlib
import io
import json
import os
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
# 被测脚本与 kconfiglib 都在本目录。
sys.path.insert(0, HERE)

import ffos_config  # noqa: E402

# 仓库根：tools/kconfig/ 的上两级。
REPO_ROOT = os.path.dirname(os.path.dirname(HERE))
# 仓库里真实的 Kconfig 与清单。
REPO_KCONFIG = os.path.join(REPO_ROOT, "Kconfig")
REPO_MANIFEST = os.path.join(REPO_ROOT, "internal", "internalapps", "apps.json")

# 随仓库自带的 kconfiglib 文件及其 SHA-256（与 tools/kconfig/README.md 的记录一致）。
VENDORED = {
    "kconfiglib.py": "d81c16ca77a451e52e93c99d39ad9451d645506450766c9a6b7193d55c439103",
    "menuconfig.py": "dd5773ad8aabb348201f60ade19059586f4d550129604552b845968214861fe9",
    "LICENSE.kconfiglib": "4a5f66f112ae14d59e106d55186ec0ea873f694d6b70e218ca5c8a6bc608058a",
}


def write(path, body):
    """把文本写入文件（UTF-8），父目录必须已存在。"""
    with open(path, "w", encoding="utf-8") as f:
        f.write(body)


def make_tree(tmpdir, symbols, config_body=None):
    """在临时目录里生成一份小 Kconfig 与对应的 apps.json。

    symbols：[(id, title)]，按顺序写入「内置应用」菜单，每个都是 default y 的 bool。
    config_body：不为 None 时写入 .config 的内容。
    返回 (kconfig_file, manifest_file, config_file)。
    """
    kconfig_file = os.path.join(tmpdir, "Kconfig")
    manifest_file = os.path.join(tmpdir, "apps.json")
    config_file = os.path.join(tmpdir, ".config")
    blocks = []
    for app_id, title in symbols:
        blocks.append(
            'config %s\n\tbool "%s"\n\tdefault y\n\n' % (ffos_config.id_to_symbol(app_id), title)
        )
    write(
        kconfig_file,
        'mainmenu "测试配置"\n\nmenu "内置应用"\n\n' + "".join(blocks) + "endmenu\n",
    )
    write(
        manifest_file,
        json.dumps([{"id": i, "title": t} for i, t in symbols], ensure_ascii=False),
    )
    if config_body is not None:
        write(config_file, config_body)
    return kconfig_file, manifest_file, config_file


def run_cli(*args, config_path, kconfig_file=None, manifest_file=None):
    """运行 ffos_config.py 的 main()，返回 (退出码, 标准输出, 标准错误)。

    config_path：写入环境变量 KCONFIG_CONFIG，决定读哪个 .config。
    kconfig_file / manifest_file：为 None 时用仓库根的真实文件；测试传入临时文件以使用小 Kconfig。
    """
    old_env = os.environ.get("KCONFIG_CONFIG")
    os.environ["KCONFIG_CONFIG"] = config_path
    out, err = io.StringIO(), io.StringIO()
    try:
        kwargs = {}
        if kconfig_file is not None:
            kwargs["kconfig_file"] = kconfig_file
        if manifest_file is not None:
            kwargs["manifest_file"] = manifest_file
        code = ffos_config.main(list(args), stdout=out, stderr=err, **kwargs)
    finally:
        if old_env is None:
            os.environ.pop("KCONFIG_CONFIG", None)
        else:
            os.environ["KCONFIG_CONFIG"] = old_env
    return code, out.getvalue(), err.getvalue()


class SymbolMappingTest(unittest.TestCase):
    """符号名与应用 ID 的映射。"""

    def test_symbol_to_id(self):
        self.assertEqual(ffos_config.symbol_to_id("APP_RESOURCE_MANAGER"), "resource-manager")
        self.assertEqual(ffos_config.id_to_symbol("resource-manager"), "APP_RESOURCE_MANAGER")
        self.assertEqual(ffos_config.symbol_to_id("APP_FILES"), "files")
        self.assertEqual(ffos_config.id_to_symbol("files"), "APP_FILES")


class EnabledAppsTest(unittest.TestCase):
    """读取选择：apps 的取值与报错。"""

    SYMBOLS = [("alpha", "甲应用"), ("beta", "乙应用"), ("gamma", "丙应用")]

    def test_no_config_outputs_nothing(self):
        """没有 .config：apps 输出空串，source 输出 default。"""
        missing = os.path.join(tempfile.mkdtemp(), "not-there")
        code, out, err = run_cli("apps", config_path=missing)
        self.assertEqual((code, out), (0, "\n"), err)
        code, out, err = run_cli("source", config_path=missing)
        self.assertEqual((code, out), (0, "default\n"), err)

    def test_enabled_apps_follow_kconfig_order(self):
        """三个符号全开：按 Kconfig 中的定义顺序输出。"""
        tmp = tempfile.mkdtemp()
        kconfig, _, config = make_tree(
            tmp,
            self.SYMBOLS,
            "# 写入顺序故意与定义顺序不同\nCONFIG_APP_GAMMA=y\nCONFIG_APP_ALPHA=y\nCONFIG_APP_BETA=y\n",
        )
        self.assertEqual(
            ffos_config.enabled_apps(ffos_config.load_kconfig(kconfig, config)),
            ["alpha", "beta", "gamma"],
        )

    def test_disabled_symbol_is_omitted(self):
        """关闭 beta：输出里没有 beta，其余保持顺序。"""
        tmp = tempfile.mkdtemp()
        kconfig, _, config = make_tree(
            tmp,
            self.SYMBOLS,
            "CONFIG_APP_ALPHA=y\n# CONFIG_APP_BETA is not set\nCONFIG_APP_GAMMA=y\n",
        )
        self.assertEqual(
            ffos_config.enabled_apps(ffos_config.load_kconfig(kconfig, config)),
            ["alpha", "gamma"],
        )

    def test_missing_entry_uses_default(self):
        """.config 只写了 alpha：其余两个按默认值编入。"""
        tmp = tempfile.mkdtemp()
        kconfig, _, config = make_tree(tmp, self.SYMBOLS, "CONFIG_APP_ALPHA=y\n")
        self.assertEqual(
            ffos_config.enabled_apps(ffos_config.load_kconfig(kconfig, config)),
            ["alpha", "beta", "gamma"],
        )

    def test_all_disabled_is_an_error(self):
        """全部关闭：ConfigError，提示至少选择一个。"""
        tmp = tempfile.mkdtemp()
        kconfig, _, config = make_tree(
            tmp,
            self.SYMBOLS,
            "# CONFIG_APP_ALPHA is not set\n# CONFIG_APP_BETA is not set\n# CONFIG_APP_GAMMA is not set\n",
        )
        with self.assertRaises(ffos_config.ConfigError) as ctx:
            ffos_config.enabled_apps(ffos_config.load_kconfig(kconfig, config))
        self.assertIn("至少选择一个", str(ctx.exception))

    def test_malformed_config_is_an_error(self):
        """.config 含无法识别的行：ConfigError。"""
        tmp = tempfile.mkdtemp()
        kconfig, _, config = make_tree(tmp, self.SYMBOLS, "this is not kconfig\n")
        with self.assertRaises(ffos_config.ConfigError):
            ffos_config.load_kconfig(kconfig, config)

    def test_unknown_symbol_in_config_is_an_error(self):
        """.config 引用了 Kconfig 里不存在的符号：ConfigError。"""
        tmp = tempfile.mkdtemp()
        kconfig, _, config = make_tree(
            tmp, self.SYMBOLS, "CONFIG_APP_ALPHA=y\nCONFIG_APP_NOPE=y\n"
        )
        with self.assertRaises(ffos_config.ConfigError):
            ffos_config.load_kconfig(kconfig, config)

    def test_missing_config_file_is_not_loaded(self):
        """.config 路径指向不存在的文件：不加载，全部按默认值。"""
        tmp = tempfile.mkdtemp()
        kconfig, _, config = make_tree(tmp, self.SYMBOLS)
        self.assertFalse(os.path.exists(config))
        self.assertEqual(
            ffos_config.enabled_apps(ffos_config.load_kconfig(kconfig, config)),
            ["alpha", "beta", "gamma"],
        )


class RepositoryTest(unittest.TestCase):
    """针对仓库里真实文件的检查。"""

    def test_repository_kconfig_enables_all_by_default(self):
        """仓库的 Kconfig 不加载 .config 时，启用的应用等于清单里的 ID 顺序。"""
        with open(REPO_MANIFEST, encoding="utf-8") as f:
            expected = [entry["id"] for entry in json.load(f)]
        self.assertEqual(ffos_config.enabled_apps(ffos_config.load_kconfig(REPO_KCONFIG)), expected)

    def test_vendored_files_unchanged(self):
        """tools/kconfig/ 下的三个第三方文件与记录的 SHA-256 一致。"""
        for name, digest in VENDORED.items():
            with open(os.path.join(HERE, name), "rb") as f:
                actual = hashlib.sha256(f.read()).hexdigest()
            self.assertEqual(actual, digest, "%s 被改动过" % name)


class CheckManifestTest(unittest.TestCase):
    """Kconfig 与 apps.json 的一致性检查。"""

    SYMBOLS = [("alpha", "甲应用"), ("beta", "乙应用"), ("gamma", "丙应用")]

    def check(self, symbols, manifest):
        """用给定的 Kconfig 符号与清单条目调用 check_manifest。

        symbols：[(id, title)]，写入临时 Kconfig。
        manifest：[(id, title)]，写入临时 apps.json。
        """
        tmp = tempfile.mkdtemp()
        kconfig, manifest_file, _ = make_tree(tmp, symbols)
        write(manifest_file, json.dumps([{"id": i, "title": t} for i, t in manifest], ensure_ascii=False))
        ffos_config.check_manifest(kconfig, manifest_file)

    def rewrite_kconfig(self, old, new):
        """生成临时 Kconfig 后替换其中一段文本，返回 (kconfig, manifest)。"""
        tmp = tempfile.mkdtemp()
        kconfig, manifest_file, _ = make_tree(tmp, self.SYMBOLS)
        with open(kconfig, encoding="utf-8") as f:
            body = f.read()
        self.assertIn(old, body)
        write(kconfig, body.replace(old, new))
        return kconfig, manifest_file

    def test_matching_manifest_passes(self):
        """一致的 Kconfig 与 apps.json：不抛异常。"""
        self.check(self.SYMBOLS, self.SYMBOLS)

    def test_missing_symbol_is_reported(self):
        """Kconfig 少一个符号：报错并指出缺失的 ID。"""
        with self.assertRaises(ffos_config.ConfigError) as ctx:
            self.check(self.SYMBOLS[:2], self.SYMBOLS)
        self.assertIn("gamma", str(ctx.exception))

    def test_extra_symbol_is_reported(self):
        """Kconfig 多一个符号：报错。"""
        with self.assertRaises(ffos_config.ConfigError) as ctx:
            self.check(self.SYMBOLS, self.SYMBOLS[:2])
        self.assertIn("gamma", str(ctx.exception))

    def test_order_mismatch_is_reported(self):
        """顺序不同：报错并提到「顺序」。"""
        with self.assertRaises(ffos_config.ConfigError) as ctx:
            self.check(self.SYMBOLS, [self.SYMBOLS[1], self.SYMBOLS[0], self.SYMBOLS[2]])
        self.assertIn("顺序", str(ctx.exception))

    def test_title_mismatch_is_reported(self):
        """标题不同：报错并给出两边的标题。"""
        with self.assertRaises(ffos_config.ConfigError) as ctx:
            self.check(
                self.SYMBOLS,
                [("alpha", "甲应用"), ("beta", "乙应用·改名"), ("gamma", "丙应用")],
            )
        self.assertIn("改名", str(ctx.exception))
        self.assertIn("乙应用", str(ctx.exception))

    def test_default_n_is_reported(self):
        """某个符号的默认值是 n：报错。"""
        kconfig, manifest_file = self.rewrite_kconfig(
            'config APP_BETA\n\tbool "乙应用"\n\tdefault y',
            'config APP_BETA\n\tbool "乙应用"\n\tdefault n',
        )
        with self.assertRaises(ffos_config.ConfigError) as ctx:
            ffos_config.check_manifest(kconfig, manifest_file)
        self.assertIn("beta", str(ctx.exception))

    def test_non_bool_is_reported(self):
        """某个符号不是 bool：报错。"""
        kconfig, manifest_file = self.rewrite_kconfig('bool "乙应用"', 'string "乙应用"')
        with self.assertRaises(ffos_config.ConfigError) as ctx:
            ffos_config.check_manifest(kconfig, manifest_file)
        self.assertIn("beta", str(ctx.exception))

    def test_manifest_order_is_the_desktop_order(self):
        """一致时，Kconfig 里的应用顺序就是清单顺序。"""
        self.check(self.SYMBOLS, self.SYMBOLS)
        tmp = tempfile.mkdtemp()
        kconfig, _, _ = make_tree(tmp, self.SYMBOLS)
        self.assertEqual(
            ffos_config.enabled_apps(ffos_config.load_kconfig(kconfig)),
            ["alpha", "beta", "gamma"],
        )


class FillDefaultsTest(unittest.TestCase):
    """用 Kconfig 的默认值补全 .config 中缺失的条目。"""

    SYMBOLS = [("alpha", "甲应用"), ("beta", "乙应用"), ("gamma", "丙应用")]

    def test_missing_entries_are_filled(self):
        """.config 只写了 alpha：补全后三个符号都在，其余两个为 y。"""
        tmp = tempfile.mkdtemp()
        kconfig, _, config = make_tree(tmp, self.SYMBOLS, "CONFIG_APP_ALPHA=y\n")
        ffos_config.fill_defaults(kconfig, config)
        with open(config, encoding="utf-8") as f:
            body = f.read()
        for name in ("APP_ALPHA", "APP_BETA", "APP_GAMMA"):
            self.assertIn("CONFIG_%s=y" % name, body)

    def test_values_are_kept(self):
        """.config 中关闭的 beta 补全后仍然关闭。"""
        tmp = tempfile.mkdtemp()
        kconfig, _, config = make_tree(
            tmp, self.SYMBOLS, "CONFIG_APP_ALPHA=y\n# CONFIG_APP_BETA is not set\n"
        )
        ffos_config.fill_defaults(kconfig, config)
        with open(config, encoding="utf-8") as f:
            body = f.read()
        self.assertIn("# CONFIG_APP_BETA is not set", body)
        self.assertIn("CONFIG_APP_GAMMA=y", body)

    def test_missing_config_is_an_error(self):
        """.config 不存在：ConfigError。"""
        tmp = tempfile.mkdtemp()
        kconfig, _, config = make_tree(tmp, self.SYMBOLS)
        with self.assertRaises(ffos_config.ConfigError):
            ffos_config.fill_defaults(kconfig, config)


class SelectionConsistencyTest(unittest.TestCase):
    """apps 与 show 在 .config 存在时检查 Kconfig 与清单一致；show 没有 .config 时也检查。"""

    SYMBOLS = [("alpha", "甲应用"), ("beta", "乙应用"), ("gamma", "丙应用")]

    def run_with(self, symbols, manifest, config_body):
        """在临时目录的小 Kconfig/清单/.config 上分别运行 apps 与 show。

        symbols：Kconfig 里的符号；manifest：apps.json 的内容（故意可以与 Kconfig 不同）。
        config_body：为 None 时不创建 .config（对应没有 .config 的环境）。
        返回 [(子命令, 退出码, 标准输出, 标准错误)]。
        """
        tmp = tempfile.mkdtemp()
        kconfig, manifest_file, config = make_tree(tmp, symbols, config_body)
        write(manifest_file, json.dumps([{"id": i, "title": t} for i, t in manifest], ensure_ascii=False))
        results = []
        for sub in ("apps", "show"):
            code, out, err = run_cli(
                sub, config_path=config, kconfig_file=kconfig, manifest_file=manifest_file
            )
            results.append((sub, code, out, err))
        return results

    def test_consistent_manifest_passes(self):
        """一致的 Kconfig 与清单：apps 与 show 都成功。"""
        results = self.run_with(self.SYMBOLS, self.SYMBOLS, "CONFIG_APP_ALPHA=y\n")
        for sub, code, out, err in results:
            self.assertEqual(code, 0, "%s 应成功：%s" % (sub, err))
        self.assertEqual(results[0][2].strip(), "alpha,beta,gamma")

    def test_apps_fails_when_manifest_has_extra_app(self):
        """清单多出一个 Kconfig 里没有的应用：apps 以非 0 退出并指出该应用。"""
        extra = self.SYMBOLS + [("delta", "丁应用")]
        results = self.run_with(self.SYMBOLS, extra, "CONFIG_APP_ALPHA=y\n")
        for sub, code, out, err in results:
            self.assertNotEqual(code, 0, "%s 应因清单与 Kconfig 不一致而失败" % sub)
            self.assertIn("delta", err)

    def test_apps_fails_when_order_differs(self):
        """两边顺序不同：apps 以非 0 退出。"""
        reordered = [self.SYMBOLS[1], self.SYMBOLS[0], self.SYMBOLS[2]]
        results = self.run_with(self.SYMBOLS, reordered, "CONFIG_APP_ALPHA=y\n")
        for sub, code, out, err in results:
            self.assertNotEqual(code, 0, "%s 应因顺序不一致而失败" % sub)

    def test_no_config_skips_manifest_check(self):
        """没有 .config 时 apps 只输出空串，不读清单（清单是否一致由 check 与 make test-kconfig 负责）。"""
        tmp = tempfile.mkdtemp()
        kconfig, _, missing = make_tree(tmp, self.SYMBOLS, None)
        code, out, err = run_cli("apps", config_path=missing, kconfig_file=kconfig)
        self.assertEqual((code, out), (0, "\n"), err)

    def test_show_without_config_fails_when_manifest_differs(self):
        """没有 .config 时 show 仍检查 Kconfig 与清单一致，不一致时非 0 退出并给出与 check 相同的原因。"""
        extra = self.SYMBOLS + [("delta", "丁应用")]
        results = self.run_with(self.SYMBOLS, extra, None)
        for sub, code, out, err in results:
            if sub == "apps":
                continue  # apps 在没有 .config 时不检查清单，这里只断言 show
            self.assertNotEqual(code, 0, "show 应因清单与 Kconfig 不一致而失败")
            self.assertIn("delta", err)
            self.assertIn("ffos_config:", err)

    def test_show_without_config_passes_when_consistent(self):
        """没有 .config 且 Kconfig 与清单一致：show 正常列出全部应用。"""
        results = self.run_with(self.SYMBOLS, self.SYMBOLS, None)
        for sub, code, out, err in results:
            if sub == "apps":
                continue
            self.assertEqual(code, 0, "show 应成功：%s" % err)
            for app_id, title in self.SYMBOLS:
                self.assertIn(app_id, out)
                self.assertIn(title, out)
            self.assertIn("默认全部", out)


class RepositoryCheckTest(unittest.TestCase):
    """针对仓库真实文件的 check 与 show。"""

    def test_repository_check_passes(self):
        """仓库的 Kconfig 与 apps.json 一致；没有 .config 时 check 退出码 0 且无输出。"""
        ffos_config.check_manifest(REPO_KCONFIG, REPO_MANIFEST)
        missing = os.path.join(tempfile.mkdtemp(), "not-there")
        code, out, err = run_cli("check", config_path=missing)
        self.assertEqual((code, out), (0, ""), err)

    def test_repository_show(self):
        """show 列出清单里的每个应用，均为已启用，来源为默认全部。"""
        missing = os.path.join(tempfile.mkdtemp(), "not-there")
        code, out, err = run_cli("show", config_path=missing)
        self.assertEqual(code, 0, err)
        with open(REPO_MANIFEST, encoding="utf-8") as f:
            manifest = json.load(f)
        for entry in manifest:
            self.assertIn(entry["id"], out)
            self.assertIn(entry["title"], out)
        self.assertEqual(out.count("已启用"), len(manifest))
        self.assertIn("默认全部", out)


if __name__ == "__main__":
    unittest.main()
