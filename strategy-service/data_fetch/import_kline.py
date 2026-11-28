#!/usr/bin/env python3
"""行情K线导入脚本：CSV -> MySQL kline_bars 表（可重入）

将 data/csv/{code}.csv 的1分钟K线导入 kline_bars 表，
作为回放/回测的统一数据源（入库后CSV文件不再被Go直接读取，弃用CSV数据链路）。

用法：
    python import_kline.py                   # 导入全部标的
    python import_kline.py --symbols 600519 000001
    python import_kline.py --dry-run         # 只统计每个文件行数，不写库

约定：
    - 表在 deploy/mysql/init/01_schema.sql 中定义（kline_bars）
    - 唯一键 (symbol, ts)，同一条重复导入按 ON DUPLICATE KEY UPDATE 覆盖，幂等
    - 连接信息与 trading-core/config/config.yaml 的 MySQL DSN 对齐
"""

import argparse
import csv
from pathlib import Path

import pymysql

HOST, PORT, USER, PASSWORD, DB, CHARSET = (
    "127.0.0.1", 3306, "simtrade", "simtrade123", "simtrade", "utf8mb4",
)
CSV_DIR = Path(__file__).resolve().parents[2] / "data" / "csv"
SYMBOLS = ["600519", "000001", "300750", "601318", "002594"]
BATCH = 5000


def read_csv_rows(path: Path) -> list[tuple]:
    """读取CSV（time,open,high,low,close,volume），校验并返回可插参数。"""
    rows = []
    with open(path, newline="", encoding="utf-8") as f:
        reader = csv.DictReader(f)
        header = reader.fieldnames or []
        if header != ["time", "open", "high", "low", "close", "volume"]:
            raise ValueError(f"{path.name} 表头不合法: {header}")
        for i, row in enumerate(reader, start=2):
            # 时间列格式 YYYY-MM-DD HH:MM:SS；数值转字符串原样入库（DECIMAL(12,3)）
            ts = row["time"].strip()
            if len(ts) != 19 or ts[4] != "-" or ts[7] != "-":
                raise ValueError(f"{path.name} 第{i}行时间格式非法: {ts!r}")
            rows.append((
                ts,
                row["open"].strip(), row["high"].strip(),
                row["low"].strip(), row["close"].strip(),
                int(row["volume"]),
            ))
    # 确保时间有序（Go加载器校验严格递增）
    prev = None
    for ts, *_ in rows:
        if prev is not None and ts <= prev:
            raise ValueError(f"{path.name} 时间未严格递增: {prev} -> {ts}")
        prev = ts
    return rows


def import_symbol(conn, code: str, path: Path, dry_run: bool) -> int:
    rows = read_csv_rows(path)
    if dry_run:
        print(f"  [dry-run] {code}: {path.name} 共 {len(rows)} 行")
        return len(rows)
    inserted = 0
    with conn.cursor() as cur:
        for i in range(0, len(rows), BATCH):
            chunk = rows[i : i + BATCH]
            values = [(code, *r) for r in chunk]
            placeholders = ",".join(["(%s,%s,%s,%s,%s,%s,%s)"] * len(chunk))
            sql = (
                f"INSERT INTO kline_bars (symbol, ts, open, high, low, close, volume) "
                f"VALUES {placeholders} "
                f"ON DUPLICATE KEY UPDATE open=VALUES(open), high=VALUES(high), "
                f"low=VALUES(low), close=VALUES(close), volume=VALUES(volume)"
            )
            flat = [v for row in values for v in row]
            cur.execute(sql, flat)
            inserted += cur.rowcount
    conn.commit()
    print(f"  ✓ {code}: {path.name} 写入 {len(rows)} 行 (受影响 {inserted})")
    return len(rows)


def main():
    ap = argparse.ArgumentParser(description="CSV K线导入 MySQL kline_bars")
    ap.add_argument("--symbols", nargs="*", default=SYMBOLS, help="标的列表，默认全部")
    ap.add_argument("--dry-run", action="store_true", help="只统计不写库")
    args = ap.parse_args()

    total = 0
    for code in args.symbols:
        path = CSV_DIR / f"{code}.csv"
        if not path.exists():
            print(f"  ! 跳过 {code}: 文件不存在 {path.name}")
            continue
        total += import_symbol(None, code, path, True) if args.dry_run else 0

    if args.dry_run:
        print(f"dry-run 合计 {total} 行")
        return

    conn = pymysql.connect(host=HOST, port=PORT, user=USER, password=PASSWORD,
                           database=DB, charset=CHARSET, autocommit=False)
    try:
        for code in args.symbols:
            path = CSV_DIR / f"{code}.csv"
            if path.exists():
                import_symbol(conn, code, path, False)
        with conn.cursor() as cur:
            cur.execute("SELECT symbol, COUNT(*) FROM kline_bars GROUP BY symbol ORDER BY symbol")
            print("入库统计:")
            for symbol, n in cur.fetchall():
                print(f"  {symbol}: {n}")
    finally:
        conn.close()


if __name__ == "__main__":
    main()