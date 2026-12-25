from align.lyrics import parse
from align.text import fold, romanise, similarity, words

SONG = """[Intro - Picked Acoustic Guitar]

[Verse 1 - Deep Male Vocal, Acoustic Guitar]
Um halb eins schlägt die Klappe zu
Im ganzen Haus ist endlich Ruh

[Chorus - Small Mixed Choir Joins]
Salome, Salome
(Salome)
Guten Morgen (guten Morgen)
...
"""


def test_fold():
    assert fold("Schlägt die Straße – weiß, grösser!") == "schlagt die strasse weiss grosser"
    assert fold("Gäb's dort") == "gabs dort"
    assert fold("Café déjà") == "cafe deja"
    assert fold("  ...  ") == ""


def test_numbers_are_spelled_out_in_the_songs_language():
    assert words("Um 5 kratzt du", "de") == ["um", "funf", "kratzt", "du"]
    assert words("Um fünf kratzt du", "de") == ["um", "funf", "kratzt", "du"]
    assert words("at 5", "en") == ["at", "five"]
    assert words("im Jahr 1999", "de") == ["im", "jahr", "1999"]


def test_romanise_keeps_only_the_aligner_alphabet():
    assert romanise("Um 5 schlägt's, 1999!", "de") == ["um", "funf", "schlagts"]
    assert romanise("雪が降る") == []


def test_similarity_ignores_spaces():
    assert similarity("velo dach", "velodach") == 1.0
    assert similarity("", "abc") == 0.0
    assert 0.5 < similarity("die lucke wo der igel ruht", "die lucke wo der riegel tut") < 1.0


def test_parse_headings_backing_and_index():
    lines = parse(SONG, "de")
    assert [l.index for l in lines] == [3, 4, 7, 8, 9]
    assert [l.section for l in lines] == ["Verse 1", "Verse 1", "Chorus", "Chorus", "Chorus"]
    assert [l.backing for l in lines] == [False, False, False, True, False]
    assert lines[0].text == "Um halb eins schlägt die Klappe zu"
    assert lines[0].words == ("um", "halb", "eins", "schlagt", "die", "klappe", "zu")
    assert lines[3].text == "(Salome)" and lines[3].words == ("salome",)


def test_parse_inline_echo_is_optional_text():
    line = parse(SONG, "de")[4]
    assert not line.backing
    assert line.words == ("guten", "morgen")
    assert line.echo == ("guten", "morgen", "guten", "morgen")


def test_parse_nothing_sung():
    assert parse("[Intro]\n\n[Outro - Fade]\n") == []
    assert parse("") == []


def test_parse_text_before_any_heading_and_odd_parentheses():
    lines = parse("La la (la\n[Bridge]\n)")
    assert [(l.section, l.words) for l in lines] == [("", ("la", "la", "la"))]
