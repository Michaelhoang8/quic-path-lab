"""Make spares with zfec, a Python and C library, for the Go and JavaScript copies to match: python same.py

With --check, makes sure same.json is what zfec says today.
"""

import json
from pathlib import Path
import random
import sys

import zfec

HERE = Path(__file__).resolve().parent


def cases():
    dice = random.Random(8)
    for k, extra, size in [
        (8, 4, 21),
        (1, 3, 9),
        (2, 1, 5),
        (8, 6, 40),
        (20, 10, 33),
        (200, 55, 4),
    ]:
        pieces = [bytes(dice.randrange(256) for _ in range(size)) for _ in range(k)]
        spares = zfec.Encoder(k, k + extra).encode(pieces, list(range(k, k + extra)))
        yield {"pieces": [p.hex() for p in pieces], "spares": [s.hex() for s in spares]}


text = json.dumps(list(cases()), indent=0) + "\n"
if "--check" in sys.argv:
    assert (HERE / "same.json").read_text(encoding="utf-8") == text
    print("Same as zfec")
else:
    (HERE / "same.json").write_text(text, encoding="utf-8", newline="\n")
