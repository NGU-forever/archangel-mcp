"""Pinyin expansion with a deterministic stdlib fallback.

``pypinyin`` is the production path (heteronyms on). CI and offline unit tests
must not require it, so a compact mapping covers common Star Citizen terms and
unknown Han characters degrade to a stable synthetic syllable instead of
crashing.
"""

from __future__ import annotations

import itertools
import re

HAN_RE = re.compile(r"[\u3400-\u9fff]")


def han_count(text: str) -> int:
    return len(HAN_RE.findall(text or ""))


# Compact fallback for the most common SC terms. Multi-reading characters keep
# every reading so heteronym expansion still works without pypinyin.
FALLBACK_SYLLABLES: dict[str, tuple[str, ...]] = {
    "重": ("zhong", "chong"), "行": ("xing", "hang"), "弹": ("dan", "tan"), "型": ("xing",),
    "导": ("dao",), "卡": ("ka",), "拉": ("la",), "克": ("ke",), "客": ("ke",),
    "大": ("da",), "力": ("li",), "神": ("shen",), "金": ("jin",), "牛": ("niu",),
    "座": ("zuo",), "毛": ("mao",), "虫": ("chong",), "铁": ("tie",), "甲": ("jia",),
    "短": ("duan",), "剑": ("jian",), "流": ("liu",), "星": ("xing",), "十": ("shi",),
    "字": ("zi",), "军": ("jun",), "斯": ("si",), "坦": ("tan",), "顿": ("dun",),
    "派": ("pai",), "罗": ("luo",), "护": ("hu",), "盾": ("dun",), "量": ("liang",),
    "子": ("zi",), "引": ("yin",), "擎": ("qing",), "冷": ("leng",), "却": ("que",),
    "器": ("qi",), "头": ("tou",), "盔": ("kui",), "步": ("bu",), "枪": ("qiang",),
    "机": ("ji",), "激": ("ji",), "光": ("guang",), "地": ("di",), "雷": ("lei",),
    "视": ("shi",), "差": ("cha",), "贸": ("mao",), "易": ("yi",), "发": ("fa",),
    "展": ("zhan",), "局": ("ju",), "管": ("guan",), "理": ("li",), "处": ("chu",),
    "空": ("kong",), "间": ("jian",), "站": ("zhan",), "卫": ("wei",), "行": ("xing", "hang"),
    "球": ("qiu",), "系": ("xi",), "任": ("ren",), "务": ("wu",), "货": ("huo",),
    "舱": ("cang",), "价": ("jia",), "格": ("ge",), "买": ("mai",), "卖": ("mai",),
    "民": ("min",), "用": ("yong",), "工": ("gong",), "业": ("ye",), "隐": ("yin",),
    "身": ("shen",), "竞": ("jing",), "速": ("su",), "区": ("qu",), "城": ("cheng",),
    "前": ("qian",), "哨": ("shao",), "终": ("zhong",), "端": ("duan",), "海": ("hai"),
    "盗": ("dao",), "船": ("chuan",), "飞": ("fei",), "武": ("wu",), "装": ("zhuang"),
    "配": ("pei",), "件": ("jian",), "采": ("cai",), "矿": ("kuang",), "石": ("shi"),
}

# Common phonetic spellings used by players that are not literal pinyin.
COLLOQUIAL_ROMAN: dict[str, str] = {
    "卡拉客": "kalake",
    "金牛康尼": "jinniukangni",
    "大力神": "dalishen",
    "毛虫": "maochong",
}


def _fallback_char(char: str) -> tuple[str, ...]:
    if char in FALLBACK_SYLLABLES:
        return FALLBACK_SYLLABLES[char]
    if char.isascii():
        return (char.lower(),) if char.isalnum() else ()
    if HAN_RE.match(char):
        # Stable, collision-resistant placeholder: still lets edit distance
        # catch Latin typos, and never crashes.
        return (f"u{ord(char):04x}",)
    return ()


class PinyinEngine:
    """Expand text into (full pinyin, abbreviation) pairs."""

    def __init__(self, use_pypinyin: bool = True) -> None:
        self._lazy = None
        if use_pypinyin:
            try:  # optional dependency
                from pypinyin import Style, pinyin  # type: ignore

                self._lazy = (Style, pinyin)
            except ImportError:
                self._lazy = None

    @property
    def backend(self) -> str:
        return "pypinyin" if self._lazy else "fallback"

    def syllables(self, text: str) -> list[tuple[str, ...]]:
        if self._lazy:
            style, pinyin = self._lazy
            raw = pinyin(text, heteronym=True, style=style.NORMAL, errors="default")
            return [tuple(x.lower() for x in item if x) or ("",) for item in raw]
        out: list[tuple[str, ...]] = []
        for char in text:
            out.append(_fallback_char(char) or (char.lower(),))
        return out

    def expand(self, text: str) -> list[tuple[str, str]]:
        text = (text or "").strip()
        if not text:
            return []
        if text in COLLOQUIAL_ROMAN:
            full = COLLOQUIAL_ROMAN[text]
            return [(full, full[0])]
        parts = self.syllables(text)
        results: list[tuple[str, str]] = []
        # Cap combinations so a long heteronym name cannot explode.
        for combo in itertools.islice(itertools.product(*parts), 64):
            syllables = [s for s in combo if s]
            if not syllables:
                continue
            full = "".join(syllables)
            abbr = "".join(s[0] for s in syllables if s)
            pair = (full.lower(), abbr.lower())
            if pair not in results:
                results.append(pair)
        return results


_DEFAULT_ENGINE = PinyinEngine()


def expand_pinyin(text: str, engine: PinyinEngine | None = None) -> list[tuple[str, str]]:
    return (engine or _DEFAULT_ENGINE).expand(text)
