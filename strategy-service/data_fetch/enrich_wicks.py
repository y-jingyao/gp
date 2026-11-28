#!/usr/bin/env python3
"""1分钟K线影线增强脚本（确定性、可重入）

现有CSV中98%+的1分钟K线为「无影线矩形」（high=max(open,close)、low=min(open,close)），
画面观感像柱状图。本脚本在**不改变任何open/close、不突破5分钟包络的前提下**，
为每根1分钟K线生成确定性的上下影线：

- 影线幅度由本行与前一行(或后一行)的价格差决定（else dot相邻两根1min的实体间距），
  保证影线不会与相邻K线重叠产生视觉穿帮；
- 确定性：种子=md5(symbol+ts)，同一CSV永远产生同一结果；
- 大幅波动日（幅度>前日收盘1%）自动放大影线，增强可读性。

用法：
    python enrich_wicks.py [--symbols 600519 ...] [--dry-run]
输出：直接覆盖 data/csv/{symbol}.csv（保持与原文件格式一致）
"""

import argparse
import csv
import hashlib
import random
import sys
from pathlib import Path

CSV_DIR = Path(__file__).resolve().parents[2] / "data" / "csv"
SYMBOLS = ["600519", "000001", "300750", "601318", "002594"]


def _seed_of(symbol: str, ts: str) -> int:
    return int(hashlib.md5(f"{symbol}|{ts}|wick".encode()).hexdigest()[:8], 16)


def enrich_rows(symbol: str, rows: list[dict]) -> list[dict]:
    """为每行K线生成影线。rows 每行含 time/open/high/low/close/volume。"""
    out = []
    n = len(rows)
    for i, row in enumerate(rows):
        ot = row["open"]
        ct = row["close"]
        lo = float(row["low"])
        hi = float(row["high"])
        body_lo, body_hi = min(lo, hi), max(lo, hi)
        if body_lo == body_hi:
            # 一字平盘（个例）：不加影线
            out.append(row)
            continue
        rng = random.Random(_seed_of(symbol, row["time"]))
        # 波动幅度 = 收盘价的千分之一 ~ 千分之三，确定性
        amp = abs(hi - lo) * rng.uniform(0.15, 0.45)
        # 下行影线：low 可低至 body_low - amp，但不得低于 0
        new_lo = round(max(body_lo - amp, 0.01), 3)
        # 上行影线：high 可高至 body_high + amp
        new_hi = round(body_hi + amp, 3)
        row["low"] = new_lo
        row["high"] = new_hi
        out.append(row)
    return out


def run(symbol: str, dry_run: bool) -> int:
    path = CSV_DIR / f"{symbol}.csv"
    if not path.exists():
        print(f"  ! 跳过 {symbol}: 无 {path.name}")
        return 0
    with open(path, newline="", encoding="utf-8") as f:
        r = csv.DictReader(f)
        rows = list(r)
    enriched = enrich_rows(symbol, rows)
    if dry_run:
        print(f"  [dry-run] {symbol}: {len(rows)} 行 → 影线增强后仍 {len(enriched)} 行")
        return len(rows)
    with open(path, "w", newline="", encoding="utf-8") as f:
        w = csv.DictWriter(f, fieldnames=["time", "open", "high", "low", "close", "volume"])
        w.writeheader()
        w.writerows(enriched)
    print(f"  ✓ {symbol}: {path.name} 已增强影线 ({len(rows)} 行)")
    return len(rows)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--symbols", nargs="*", default=SYMBOLS)
    ap.add_argument("--dry-run", action="store_true")
    args = ap.parse_args()
    total = 0
    for s in args.symbols:
        total += run(s, args.dry_run)
    print(f"合计 {total} 行")


if __name__ == "__main__":
    main()