# SPDX-License-Identifier: GPL-3.0-only
"""Stage operator-supplied base portraits alongside the account site."""
import argparse
from pathlib import Path
from shutil import copyfile

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("portraits", type=Path, help="Folder containing C001.png through C098.png")
parser.add_argument("--site", type=Path, default=Path(__file__).resolve().parents[1] / "web/site")
args = parser.parse_args()
sources = [args.portraits / f"C{i:03d}.png" for i in range(1, 99)]
for source in sources:
    with source.open("rb") as stream:
        if stream.read(8) != bytes.fromhex("89504e470d0a1a0a"):
            parser.error(f"Expected PNG portrait at {source}")
dest = args.site / "site-assets/hunters"
dest.mkdir(parents=True, exist_ok=True)
for source in sources:
    copyfile(source, dest / source.name)
print(f"Staged {len(sources)} base portraits in {dest}")
