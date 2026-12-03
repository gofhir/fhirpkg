"""Pruebas de manifest_diff.py. Uso: python3 -I scripts/manifest_diff_test.py"""
import os
import subprocess
import sys
import tempfile

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
import manifest_diff as md  # noqa: E402


def row(t, c, url, ver, pkg="p"):
    return "\t".join([t, c, url, ver, pkg])


def test_compare():
    a = [row("A", "x", "u1", "1"), row("A", "y", "u2", "1"), row("A", "z", "u3", "1")]
    # Cambia solo la versión de x: se ve como cambio y la tabla la muestra.
    b = [row("A", "x", "u1", "2"), row("A", "y", "u2", "1"), row("A", "z", "u3", "1")]
    ch, ro = md.compare(a, b)
    assert [k for k, _, _ in ch] == [("A", "x")] and not ro
    assert md.url_version(ch[0][1]) == "u1|1" and md.url_version(ch[0][2]) == "u1|2"
    # El orden de las comunes cambia aunque otra fila cambie o aparezca.
    c = [row("A", "z", "u3", "1"), row("A", "x", "u1", "2"), row("A", "y", "u2", "1"), row("A", "w", "u4", "1")]
    ch, ro = md.compare(a, c)
    assert ro and len(ch) == 2
    # Una fila que desaparece sin mover las demás no es reorden.
    ch, ro = md.compare(a, a[:2])
    assert not ro and len(ch) == 1


def test_missing_scenario():
    with tempfile.TemporaryDirectory() as d:
        for n, files in (("before", ["a.tsv", "b.tsv"]), ("after", ["a.tsv"])):
            os.mkdir(os.path.join(d, n))
            for f in files:
                open(os.path.join(d, n, f), "w").write(row("A", "x", "u", "1") + "\n")
        r = subprocess.run([sys.executable, "-I", os.path.join(HERE, "manifest_diff.py"), os.path.join(d, "before"), os.path.join(d, "after")], capture_output=True, text=True)
        assert r.returncode != 0 and "b.tsv" in r.stderr, (r.returncode, r.stderr)
        open(os.path.join(d, "after", "b.tsv"), "w").write(row("A", "x", "u", "1") + "\n")
        r = subprocess.run([sys.executable, "-I", os.path.join(HERE, "manifest_diff.py"), os.path.join(d, "before"), os.path.join(d, "after")], capture_output=True, text=True)
        assert r.returncode == 0, r.stderr


if __name__ == "__main__":
    test_compare()
    test_missing_scenario()
    print("ok")
