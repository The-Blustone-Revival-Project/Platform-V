# SPDX-License-Identifier: GPL-3.0-only
"""Vendor a pinned word-list snapshot without installing or running upstream code."""
import hashlib
import json
from pathlib import Path
from urllib.request import Request, urlopen

COMMIT = "0ae3460863120bc671361b9403cc65d5f2075b89"
REPOSITORY = "https://github.com/coffee-and-fun/google-profanity-words"
BASE = f"https://raw.githubusercontent.com/coffee-and-fun/google-profanity-words/{COMMIT}"
DESTINATION = Path(__file__).resolve().parents[1] / "config/nicknames/google-profanity-words"


def main():
    # Keep original bytes and language files, including their attribution.
    # Matching/normalization belongs to the nickname service, not this importer.
    paths = ["LICENSE"] + [f"data/{language}.txt" for language in ("ar", "en", "es", "fr", "ga", "zh")]
    downloaded = {}
    manifest = {"repository": REPOSITORY, "commit": COMMIT, "license": "MIT", "files": {}}
    for path in paths:
        request = Request(f"{BASE}/{path}", headers={"User-Agent": "Blustone-PlatformV-data-import"})
        with urlopen(request, timeout=30) as response:
            data = response.read(1_048_577)
        if len(data) > 1_048_576:
            raise ValueError("Unexpectedly large word-list file")
        text = data.decode("utf-8-sig")
        if path != "LICENSE" and not any(line.strip() for line in text.splitlines()):
            raise ValueError("Empty word list")
        downloaded[path] = data
        metadata = {"sha256": hashlib.sha256(data).hexdigest(), "bytes": len(data)}
        if path != "LICENSE":
            metadata["nonempty_lines"] = sum(bool(line.strip()) for line in text.splitlines())
        manifest["files"][path] = metadata
    if "MIT License" not in downloaded["LICENSE"].decode("utf-8"):
        raise ValueError("Unexpected upstream license")
    for path, data in downloaded.items():
        target = DESTINATION / path
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes(data)
    (DESTINATION / "manifest.json").write_text(json.dumps(manifest, indent=2) + "\n", encoding="utf-8")
    print(f"Imported {len(paths) - 1} language lists at {COMMIT}; original bytes and MIT license preserved.")


if __name__ == "__main__":
    main()
