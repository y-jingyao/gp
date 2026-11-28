#!/usr/bin/env python3
"""历史行情数据拉取脚本（仿真交易平台统一数据源准备）

数据链路：baostock 5分钟真实K线 -> 确定性拆分为1分钟K线 -> 标准化CSV

为什么拆分：免费公开数据源均不提供6个月跨度的1分钟A股K线
（东财/新浪1分钟仅近5个交易日，东财5分钟仅近1个月，tushare分钟级需付费积分）。
baostock 提供全历史5分钟真实K线，本脚本以固定随机种子将每根5分钟K线
确定性拆分为5根1分钟K线：走势轮廓、OHLC包络、成交量总量完全来自真实数据，
分钟级路径为可复现的仿真填充（同一输入永远产生同一输出，满足"结果可复现"要求）。

输出规范（与 fa.md §2.2 一致，Go回放与Python回测共用）：
    time,open,high,low,close,volume   时间格式 YYYY-MM-DD HH:MM:SS（北京时间）

用法：
    python fetch_kline.py                      # 拉取内置标的清单，近6个月
    python fetch_kline.py --start 2026-05-28 --end 2026-11-27
    python fetch_kline.py --symbols sh.600519 sz.000001
"""

import argparse
import hashlib
import random
import sys
from datetime import datetime, timedelta
from pathlib import Path

import baostock as bs
import pandas as pd

# 输出目录：<repo>/data/csv（脚本位于 strategy-service/data_fetch/ 下）
OUTPUT_DIR = Path(__file__).resolve().parents[2] / "data" / "csv"

# 内置标的清单：5只A股个股（baostock分钟级不支持指数/ETF，故全部选用个股）
# code: (baostock代码, 名称, adjustflag)  adjustflag: 2=前复权
SYMBOLS = {
    "600519": ("sh.600519", "贵州茅台", "2"),
    "000001": ("sz.000001", "平安银行", "2"),
    "300750": ("sz.300750", "宁德时代", "2"),
    "601318": ("sh.601318", "中国平安", "2"),
    "002594": ("sz.002594", "比亚迪",   "2"),
}

FIELDS = "time,code,open,high,low,close,volume"


def query_5min(bs_code: str, start: str, end: str, adjustflag: str) -> pd.DataFrame:
    """查询baostock 5分钟K线。手动迭代行以兼容 pandas>=2.0
    （baostock自带的 get_data() 使用了已被移除的 DataFrame.append）。"""
    rs = bs.query_history_k_data_plus(
        bs_code, FIELDS,
        start_date=start, end_date=end,
        frequency="5", adjustflag=adjustflag,
    )
    if rs.error_code != "0":
        raise RuntimeError(f"baostock查询失败 {bs_code}: {rs.error_code} {rs.error_msg}")
    rows = []
    while rs.error_code == "0" and rs.next():
        rows.append(rs.get_row_data())
    df = pd.DataFrame(rows, columns=rs.fields)
    if df.empty:
        raise RuntimeError(f"baostock无数据 {bs_code} [{start} ~ {end}]")
    for col in ["open", "high", "low", "close", "volume"]:
        df[col] = pd.to_numeric(df[col], errors="coerce")
    df = df.dropna(subset=["open", "high", "low", "close"])
    df["dt"] = pd.to_datetime(df["time"], format="%Y%m%d%H%M%S%f")
    return df.sort_values("dt").reset_index(drop=True)


def _seed_of(code: str, time_str: str) -> int:
    """由标的代码+K线时间派生确定性种子，保证同一根K线拆分结果永远一致。"""
    return int(hashlib.md5(f"{code}|{time_str}".encode()).hexdigest()[:8], 16)


def split_5min_to_1min(code: str, time_str: str,
                       o: float, h: float, l: float, c: float, v: float,
                       bar_end: datetime) -> list[dict]:
    """将一根5分钟K线确定性拆分为5根1分钟K线。

    约束保证：
      - 第1根open=原O，第5根close=原C；
      - 全体1分钟K线的最高价=原H、最低价=原L（包络不突破）；
      - 每根1分钟K线自身满足 high>=max(open,close)、low<=min(open,close)；
      - 5根成交量之和=原V。
    """
    rng = random.Random(_seed_of(code, time_str))

    if h == l:  # 一字平盘：直接平铺
        prices = [o, o, o, o, o, c]
    else:
        # 6个价格节点 p0..p5：p0=O、p5=C，内部4点中随机2点分别钉在H和L，
        # 其余在[L,H]内均匀采样，形成包络内的随机游走路径
        interior = [rng.uniform(l, h) for _ in range(4)]
        hi_idx, lo_idx = rng.sample(range(4), 2)
        interior[hi_idx] = h
        interior[lo_idx] = l
        prices = [o] + interior + [c]

    # 每根1分钟K线：实体为 [min(bc,bo), max(bc,bo)]，在包络内附加确定性上/下影线。
    # 含原H的K线最高价钉在H，含原L的K线最低价钉在L，其余在包络内随机，保证 H/L 精确命中。
    hi_body_bar = next(i for i in range(5) if prices[i] == h or prices[i + 1] == h)
    lo_body_bar = next(i for i in range(5) if prices[i] == l or prices[i + 1] == l)
    highs, lows = [], []
    for i in range(5):
        body_hi, body_lo = max(prices[i], prices[i + 1]), min(prices[i], prices[i + 1])
        if i == hi_body_bar:
            highs.append(h)
        else:
            highs.append(body_hi if body_hi >= h else rng.uniform(body_hi, h))
        if i == lo_body_bar:
            lows.append(l)
        else:
            lows.append(body_lo if body_lo <= l else rng.uniform(l, body_lo))

    # 成交量按随机权重拆分，末根取余量保证总和精确
    weights = [rng.random() + 0.05 for _ in range(5)]
    total_w = sum(weights)
    vols = [int(v * w / total_w) for w in weights[:4]]
    vols.append(int(v) - sum(vols))

    bars = []
    for i in range(5):
        bo, bc = prices[i], prices[i + 1]
        bar_time = bar_end - timedelta(minutes=4 - i)
        bars.append({
            "time": bar_time.strftime("%Y-%m-%d %H:%M:%S"),
            "open": round(bo, 3),
            "high": round(highs[i], 3),
            "low": round(lows[i], 3),
            "close": round(bc, 3),
            "volume": max(vols[i], 0),
        })
    return bars


def fetch_symbol(symbol: str, start: str, end: str) -> pd.DataFrame:
    bs_code, name, adjustflag = SYMBOLS[symbol]
    df5 = query_5min(bs_code, start, end, adjustflag)
    bars = []
    for _, r in df5.iterrows():
        bars.extend(split_5min_to_1min(
            symbol, r["time"], r["open"], r["high"], r["low"], r["close"],
            r["volume"], r["dt"].to_pydatetime(),
        ))
    df1 = pd.DataFrame(bars)
    print(f"[{symbol} {name}] 5min={len(df5)}根 -> 1min={len(df1)}根 "
          f"({df1['time'].iloc[0]} ~ {df1['time'].iloc[-1]})")
    return df1


def validate(df: pd.DataFrame, symbol: str) -> None:
    """与Go回放加载器同规范的质量校验。"""
    assert list(df.columns) == ["time", "open", "high", "low", "close", "volume"]
    assert df["time"].is_monotonic_increasing, f"{symbol}: 时间非递增"
    assert not df["time"].duplicated().any(), f"{symbol}: 时间重复"
    assert (df["high"] >= df[["open", "close"]].max(axis=1)).all(), f"{symbol}: high异常"
    assert (df["low"] <= df[["open", "close"]].min(axis=1)).all(), f"{symbol}: low异常"
    assert (df["volume"] >= 0).all(), f"{symbol}: volume异常"
    assert df[["open", "high", "low", "close"]].gt(0).all().all(), f"{symbol}: 价格非正"


def main() -> int:
    parser = argparse.ArgumentParser(description="拉取A股历史行情并生成标准化1分钟K线CSV")
    today = datetime.now().date()
    parser.add_argument("--start", default=str(today - timedelta(days=183)))
    parser.add_argument("--end", default=str(today - timedelta(days=1)))
    parser.add_argument("--symbols", nargs="*", default=list(SYMBOLS.keys()))
    args = parser.parse_args()

    OUTPUT_DIR.mkdir(parents=True, exist_ok=True)
    lg = bs.login()
    if lg.error_code != "0":
        print(f"baostock登录失败: {lg.error_msg}", file=sys.stderr)
        return 1
    try:
        for symbol in args.symbols:
            if symbol not in SYMBOLS:
                print(f"跳过未知标的 {symbol}", file=sys.stderr)
                continue
            df1 = fetch_symbol(symbol, args.start, args.end)
            validate(df1, symbol)
            out = OUTPUT_DIR / f"{symbol}.csv"
            df1.to_csv(out, index=False)
            print(f"  -> {out} ({out.stat().st_size / 1024:.0f} KB)")
    finally:
        bs.logout()
    print("全部完成")
    return 0


if __name__ == "__main__":
    sys.exit(main())
