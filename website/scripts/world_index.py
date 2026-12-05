"""The world files the server loads.

The Go server reads each world folder's ``index`` file and loads only the
files it names, in that order (pkg/parser ``indexedDataFileNames`` and
``ParseAllShopFiles``). Every site parser reads the world through
``indexed()`` so the site describes the same world. A file on disk that the
index does not name is never loaded by the game, and must not appear on the
site.

When a vnum is defined in more than one loaded file, the later file wins:
pkg/game indexes rooms, mobs and objects into maps in load order.
"""

from pathlib import Path

REPO = Path(__file__).resolve().parents[2]
WORLD = REPO / "lib" / "world"

SUFFIX = {"wld": ".wld", "mob": ".mob", "obj": ".obj", "zon": ".zon", "shp": ".shp"}


def indexed(kind, world=WORLD):
    """Paths of the ``kind`` files the server loads, in load order."""
    folder = Path(world) / kind
    names = []
    for line in (folder / "index").read_text(encoding="latin-1").splitlines():
        name = line.strip()
        if name == "$":
            break
        if not name or name.startswith("*"):
            continue
        if kind == "shp" and not name.endswith(SUFFIX["shp"]):
            continue
        names.append(folder / name)
    return names


def unloaded(kind, world=WORLD):
    """Files of ``kind`` on disk that the server never loads."""
    folder = Path(world) / kind
    loaded = {p.name for p in indexed(kind, world)}
    return sorted(
        p for p in folder.glob("*" + SUFFIX[kind]) if p.name not in loaded
    )
