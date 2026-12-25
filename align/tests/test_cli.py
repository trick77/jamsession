"""Unusable input fails before any model is imported: one line on stderr, nothing on stdout."""

import subprocess
import sys


def run(*args):
    return subprocess.run([sys.executable, "-m", "align", *args], capture_output=True, text=True, timeout=60)


def one_line(done):
    assert done.stdout == ""
    assert done.returncode != 0
    assert done.stderr.startswith("align: ") and done.stderr.count("\n") == 1


def test_empty_lyrics(tmp_path):
    lyrics = tmp_path / "lyrics.txt"
    lyrics.write_text("[Intro - Soft Piano]\n\n")
    audio = tmp_path / "a.mp3"
    audio.write_bytes(b"")
    one_line(run("--audio", str(audio), "--lyrics", str(lyrics), "--language", "de"))


def test_missing_audio(tmp_path):
    lyrics = tmp_path / "lyrics.txt"
    lyrics.write_text("Salome, Salome\n")
    done = run("--audio", str(tmp_path / "none.mp3"), "--lyrics", str(lyrics), "--language", "de")
    one_line(done)
    assert "no audio file" in done.stderr


def test_auto_fails_on_bad_input_like_a_code(tmp_path):
    lyrics = tmp_path / "lyrics.txt"
    lyrics.write_text("[Intro]\n\n")
    audio = tmp_path / "a.mp3"
    audio.write_bytes(b"")
    done = run("--audio", str(audio), "--lyrics", str(lyrics), "--language", "auto")
    one_line(done)
    assert "no sung line" in done.stderr
    lyrics.write_text("Salome, Salome\n")
    done = run("--audio", str(tmp_path / "none.mp3"), "--lyrics", str(lyrics), "--language", "auto")
    one_line(done)
    assert "no audio file" in done.stderr


def test_missing_lyrics_file(tmp_path):
    one_line(run("--audio", str(tmp_path / "a.mp3"), "--lyrics", str(tmp_path / "none.txt"), "--language", "de"))


def test_missing_argument():
    one_line(run("--audio", "a.mp3"))
