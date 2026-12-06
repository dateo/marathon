#!/usr/bin/env python3
"""Build a local Claude Code marketplace from a checked-out plugin repository.

Used by agents/Dockerfile:

    plugin-market.py SRC DST REF SPEC...

SRC is the repository at REF, DST the marketplace folder the image keeps
under /opt/claude-plugins; the folder's name is the marketplace's name, so it
never clashes with a marketplace Claude Code knows by itself (such as
claude-plugins-official). Each SPEC names one plugin to keep:

    NAME                    the plugin entry NAME of SRC's marketplace, with its folder
    NAME=SKILL[,SKILL...]   a new plugin NAME of the skills ./skills/SKILL in SRC

Only those plugins and the repository's licence and notice files are copied,
and DST's marketplace.json lists only them. DST/.stack-ref holds REF, which the
entrypoint compares to install a plugin again when the image brings another
commit.
"""
import json
import shutil
import sys
from pathlib import Path


def copy(src: Path, dst: Path, rel: str) -> None:
    rel = rel.removeprefix('./')
    if not rel or rel == '.':
        raise SystemExit('a plugin whose source is the whole repository needs NAME=SKILL,...')
    (dst / rel).parent.mkdir(parents=True, exist_ok=True)
    shutil.copytree(src / rel, dst / rel)


def main(argv: list[str]) -> None:
    src, dst, ref, specs = Path(argv[1]), Path(argv[2]), argv[3], argv[4:]
    market = json.loads((src / '.claude-plugin/marketplace.json').read_text())
    entries = {p['name']: p for p in market['plugins']}
    dst.mkdir(parents=True)
    plugins = []
    for spec in specs:
        name, _, skills = spec.partition('=')
        if skills:
            paths = ['./skills/' + s for s in skills.split(',')]
            for p in paths:
                copy(src, dst, p)
            plugins.append({'name': name, 'description': 'Skills ' + ', '.join(skills.split(',')),
                            'source': './', 'strict': False, 'skills': paths})
            continue
        if name not in entries:
            raise SystemExit(f'{name}: not in the marketplace of {src}')
        entry = entries[name]
        if not isinstance(entry.get('source'), str):
            raise SystemExit(f'{name}: only plugins inside the repository can be kept')
        copy(src, dst, entry['source'])
        plugins.append(entry)
    keep = {k: v for k, v in market.items() if k not in ('plugins', 'renames')}
    keep['name'] = dst.name
    (dst / '.claude-plugin').mkdir()
    (dst / '.claude-plugin/marketplace.json').write_text(json.dumps({**keep, 'plugins': plugins}, indent=2) + '\n')
    for f in src.iterdir():
        if f.is_file() and f.name.upper().startswith(('LICENSE', 'NOTICE', 'THIRD_PARTY_NOTICES')):
            shutil.copy(f, dst / f.name)
    (dst / '.stack-ref').write_text(ref + '\n')


if __name__ == '__main__':
    main(sys.argv)
