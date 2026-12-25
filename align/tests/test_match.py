from align.lyrics import parse
from align.match import match_lines
from align.text import words

VERSES = """[Verse 1]
Um halb eins schlägt die Klappe zu
Im ganzen Haus ist endlich Ruh
Du springst vom Sims aufs Velodach
Und nur die Bäckerin ist wach
"""

CHORUSES = """[Verse 1]
Um halb eins schlägt die Klappe zu
[Chorus]
Salome, Salome
Salome, Salome
[Verse 2]
Du kennst den Zaun beim Schulhaus gut
[Chorus]
Salome, Salome
Salome, Salome
[Verse 3]
Um fünf kratzt du an meiner Tür
[Chorus]
Salome, Salome
Salome, Salome
"""


def run(lyrics, transcript):
    lines = parse(lyrics, "de")
    heard = words(transcript, "de")
    spans = match_lines(lines, heard)
    return [" ".join(heard[s.first:s.last]) if s else None for s in spans]


def test_every_line_heard():
    got = run(VERSES, "um halb eins schlägt die klappe zu im ganzen haus ist endlich ruh "
                      "du springst vom sims aufs velo dach und nur die bäckerin ist wach")
    assert got == ["um halb eins schlagt die klappe zu", "im ganzen haus ist endlich ruh",
                   "du springst vom sims aufs velo dach", "und nur die backerin ist wach"]


def test_skipped_line_leaves_its_neighbours_alone():
    got = run(VERSES, "um halb eins schlägt die klappe zu "
                      "du springst vom sims aufs velodach und nur die bäckerin ist wach")
    assert got[1] is None
    assert got[0] == "um halb eins schlagt die klappe zu"
    assert got[2] == "du springst vom sims aufs velodach"
    assert got[3] == "und nur die backerin ist wach"


def test_chorus_three_times_is_told_apart_by_order():
    got = run(CHORUSES, "um halb eins schlägt die klappe zu salome salome salome salome "
                        "du kennst den zaun beim schulhaus gut salome salome salome salome "
                        "um fünf kratzt du an meiner tür salome salome salome salome")
    assert all(got)
    assert [g for g in got if "salome" in g] == ["salome salome"] * 6


def test_chorus_missing_once_does_not_borrow_from_the_next():
    # The second chorus is not in the transcript: its lines stay empty, the third keeps its own.
    lines = parse(CHORUSES, "de")
    heard = words("um halb eins schlägt die klappe zu salome salome salome salome "
                  "du kennst den zaun beim schulhaus gut "
                  "um fünf kratzt du an meiner tür salome salome salome salome", "de")
    spans = match_lines(lines, heard)
    assert [s is not None for s in spans] == [True, True, True, True, False, False, True, True, True]
    assert spans[7].first == heard.index("tur") + 1


def test_ad_libs_belong_to_no_line():
    lines = parse(VERSES, "de")
    heard = words("um halb eins schlägt die klappe zu oh yeah yeah na na na komm schon "
                  "im ganzen haus ist endlich ruh", "de")
    spans = match_lines(lines, heard)
    used = {k for s in spans if s for k in range(s.first, s.last)}
    assert [heard[k] for k in range(len(heard)) if k not in used] == "oh yeah yeah na na na komm schon".split()
    assert spans[2] is None and spans[3] is None


def test_wrong_words_still_match_with_less_likeness():
    lines = parse(VERSES, "de")
    heard = words("um halb eins schlägt die klappe zu im ganzen haus ist endlich ruh "
                  "du singst vom zins aus velo dach und nur die bäckerin ist wach", "de")
    spans = match_lines(lines, heard)
    assert all(spans)
    assert spans[0].similarity == 1.0
    assert 0.55 <= spans[2].similarity < 0.9
    assert " ".join(heard[spans[2].first:spans[2].last]) == "du singst vom zins aus velo dach"


def test_instrumental_or_foreign_transcript_matches_nothing():
    assert run(VERSES, "") == [None] * 4
    assert run(VERSES, "untertitel der amara org community vielen dank") == [None] * 4


def test_one_whole_repeat_beats_two_halves():
    # Two words for two identical lines: the first line takes both, the second is not heard.
    assert run("Salome, Salome\nSalome, Salome\n", "salome salome") == ["salome salome", None]


def test_echo_in_parentheses_may_be_heard_or_not():
    lyrics = "Guten Morgen (guten Morgen)\nDie Tasse warm in meiner Hand\n"
    assert run(lyrics, "guten morgen guten morgen die tasse warm in meiner hand")[0] == "guten morgen guten morgen"
    assert run(lyrics, "guten morgen die tasse warm in meiner hand")[0] == "guten morgen"


def test_digits_in_the_transcript():
    assert run("Um fünf kratzt du an meiner Tür\n", "um 5 kratzt du an meiner tür") == ["um funf kratzt du an meiner tur"]
