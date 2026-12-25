import pytest
from helpers import FakeRefiner, NoRefiner, by_index, say, starts

from align.place import Fit, Heard, agrees, align, increasing, inside, resume, window

VERSE = """[Verse 1 - Deep Male Vocal]
Um halb eins schlägt die Klappe zu
Im ganzen Haus ist endlich Ruh
Du springst vom Sims aufs Velodach
Und nur die Bäckerin ist wach
"""
L1, L2, L3, L4 = [line for line in VERSE.splitlines()[1:]]


def increasing_strictly(values):
    return all(a < b for a, b in zip(values, values[1:]))


class Scripted:
    """A refiner that answers the heard lines' calls with given fits, in call order, and
    finds nothing for anything else."""

    def __init__(self, fits):
        self.fits = list(fits)

    def locate(self, texts, lo, hi):
        if len(texts) != 1 or not self.fits:
            return [None] * len(texts)
        return [Fit(*self.fits.pop(0))]


def test_contract_shape():
    heard = say(L1, 10.0) + say(L2, 20.0) + say(L3, 30.0) + say(L4, 40.0)
    # The refiner finds each line's onset a little after Whisper's early word start.
    refiner = FakeRefiner([(L1, 10.8, 13.0, 0.8), (L2, 20.6, 23.0, 0.8), (L3, 30.7, 33.0, 0.8), (L4, 40.9, 43.0, 0.8)])
    result = align(VERSE, "de", heard, refiner, 60.0)
    assert {k: result[k] for k in ("version", "language", "seconds", "fidelity", "extra")} == {
        "version": 1, "language": "de", "seconds": 60.0, "fidelity": 1.0, "extra": 0.0}
    assert result["lines"][0] == {
        "index": 1, "text": L1, "section": "Verse 1", "backing": False, "state": "sure",
        "start": 10.8, "end": 13.0, "score": 0.9, "heard": "um halb eins schlägt die klappe zu"}
    assert starts(result) == [10.8, 20.6, 30.7, 40.9]
    assert list(result) == ["version", "language", "seconds", "fidelity", "extra", "lines"]


def test_skipped_line_is_unsung_and_neighbours_stay_right():
    heard = say(L1, 10.0) + say(L3, 30.0) + say(L4, 40.0)
    refiner = FakeRefiner([(L1, 10.8, 13.0, 0.8), (L3, 30.7, 33.0, 0.8), (L4, 40.9, 43.0, 0.8)])
    lines = by_index(align(VERSE, "de", heard, refiner, 60.0))
    assert lines[2] == {"index": 2, "text": L2, "section": "Verse 1", "backing": False, "state": "unsung",
                        "start": None, "end": None, "score": 0.0, "heard": ""}
    assert [lines[k]["start"] for k in (1, 3, 4)] == [10.8, 30.7, 40.9]
    assert [lines[k]["state"] for k in (1, 3, 4)] == ["sure"] * 3


def test_line_the_transcript_missed_is_found_in_the_free_stretch():
    heard = say(L1, 10.0) + say(L3, 30.0) + say(L4, 40.0)
    refiner = FakeRefiner([(L1, 10.8, 13.0, 0.8), (L2, 20.6, 23.0, 0.75), (L3, 30.7, 33.0, 0.8), (L4, 40.9, 43.0, 0.8)])
    result = align(VERSE, "de", heard, refiner, 60.0)
    line = by_index(result)[2]
    assert (line["state"], line["start"], line["end"], line["score"]) == ("unsure", 20.6, 23.0, 0.75)
    # Searched only between the neighbours: after line 1's last letter, before line 3's first.
    texts, lo, hi = refiner.calls[-1]
    assert (lo, hi) == (13.0, 30.7)
    assert result["fidelity"] == 1.0


def test_two_missed_lines_side_by_side_are_fitted_in_order():
    heard = say(L1, 10.0) + say(L4, 40.0)
    refiner = FakeRefiner([(L1, 10.8, 13.0, 0.8), (L2, 20.6, 23.0, 0.75), (L3, 30.7, 33.0, 0.3), (L4, 40.9, 43.0, 0.8)])
    result = align(VERSE, "de", heard, refiner, 60.0)
    lines = by_index(result)
    assert len(refiner.calls[-1][0]) == 2
    # Each judged by its own score: line 2 is found, line 3 fits too poorly.
    assert (lines[2]["state"], lines[2]["start"]) == ("unsure", 20.6)
    assert lines[3]["state"] == "unsung"
    assert result["fidelity"] == 0.75


def test_weak_fit_does_not_rescue_a_missed_line():
    heard = say(L1, 10.0) + say(L3, 30.0)
    refiner = FakeRefiner([(L1, 10.8, 13.0, 0.8), (L2, 20.6, 23.0, 0.5), (L3, 30.7, 33.0, 0.8)])
    result = align(VERSE, "de", heard, refiner, 60.0)
    lines = by_index(result)
    assert lines[2]["state"] == "unsung" and lines[4]["state"] == "unsung"
    assert result["fidelity"] == 0.5


def test_short_missed_line_needs_a_better_fit():
    lyrics = "\n".join([L1, "Salome", L2])
    heard = say(L1, 10.0) + say(L2, 30.0)
    truth = [(L1, 10.8, 13.0, 0.8), (L2, 30.6, 33.0, 0.8)]
    weak = align(lyrics, "de", heard, FakeRefiner(truth + [("Salome", 20.0, 21.0, 0.6)]), 60.0)
    assert weak["lines"][1]["state"] == "unsung"
    good = align(lyrics, "de", heard, FakeRefiner(truth + [("Salome", 20.0, 21.0, 0.75)]), 60.0)
    assert (good["lines"][1]["state"], good["lines"][1]["start"]) == ("unsure", 20.0)


def test_weak_fit_away_from_the_transcript_gives_the_time_but_not_the_trust():
    # A choir: the letters barely register and Whisper is seconds off. The fit still knows
    # the onset better, so its time is used; the line stays unsure.
    heard = say(L1, 10.0) + say("Salome Salome", 23.0, 1.0)
    refiner = FakeRefiner([(L1, 10.8, 13.0, 0.8), ("Salome, Salome", 20.2, 24.0, 0.05)])
    line = align(L1 + "\nSalome, Salome\n", "de", heard, refiner, 60.0)["lines"][1]
    assert (line["state"], line["start"]) == ("unsure", 20.2)


def test_weak_fit_where_a_heard_word_ends_is_sure():
    # Whisper stretched "Im" back to 20.0; the voice sets in where that word ends.
    heard = say(L1, 10.0) + [Heard("Im", 20.0, 21.2)] + say("ganzen Haus ist endlich Ruh", 21.2)
    refiner = FakeRefiner([(L1, 10.8, 13.0, 0.8), (L2, 21.15, 23.0, 0.2)])
    line = by_index(align(VERSE, "de", heard, refiner, 60.0))[2]
    assert (line["state"], line["start"]) == ("sure", 21.15)


def test_fit_glued_to_the_window_edge_is_not_used():
    # The refiner did not find line 2 where it was heard: its answer sits on the window's
    # lower edge, so the transcript's time stays, as unsure.
    heard = say(L1, 10.0) + say(L2, 20.0)
    refiner = FakeRefiner([(L1, 10.8, 13.0, 0.8)])
    lines = by_index(align(VERSE, "de", heard, refiner, 60.0))
    assert (lines[2]["state"], lines[2]["start"]) == ("unsure", 20.0)
    assert lines[1]["state"] == "sure"


def test_lonely_first_letter_on_the_edge_is_skipped():
    # The "i" of "Im" parked on the line before, at the window's edge; the rest starts at 20.6.
    heard = say(L1, 10.0) + say(L2, 20.0)
    result = align(VERSE, "de", heard, Scripted([(10.8, 13.0, 0.8), (12.61, 23.0, 0.8, 20.6)]), 60.0)
    line = by_index(result)[2]
    assert (line["state"], line["start"]) == ("sure", 20.6)


def test_wrong_words_are_unsure_unless_the_fit_vouches():
    heard = say(L1, 10.0) + say("im grossen Hof gibts endlos Schuh", 20.0)
    weak = by_index(align(VERSE, "de", heard, FakeRefiner([(L1, 10.8, 13.0, 0.8), (L2, 20.6, 23.0, 0.5)]), 60.0))
    assert (weak[2]["state"], weak[2]["start"], weak[2]["heard"]) == ("unsure", 20.6, "im grossen hof gibts endlos schuh")
    strong = by_index(align(VERSE, "de", heard, FakeRefiner([(L1, 10.8, 13.0, 0.8), (L2, 20.6, 23.0, 0.9)]), 60.0))
    assert strong[2]["state"] == "sure"


def test_chorus_three_times():
    lyrics = "\n".join(["[Verse 1]", L1, "[Chorus]", "Salome, Salome", "[Verse 2]", L2,
                        "[Chorus]", "Salome, Salome", "[Verse 3]", L3, "[Chorus]", "Salome, Salome"])
    heard = (say(L1, 10.0) + say("Salome Salome", 15.0, 1.0) + say(L2, 20.0) + say("Salome Salome", 25.0, 1.0)
             + say(L3, 30.0) + say("Salome Salome", 35.0, 1.0))
    result = align(lyrics, "de", heard, None, 60.0)
    lines = by_index(result)
    assert [lines[k]["start"] for k in (3, 7, 11)] == [15.0, 25.0, 35.0]
    assert [lines[k]["section"] for k in (1, 3, 5, 11)] == ["Verse 1", "Chorus", "Verse 2", "Chorus"]
    assert increasing_strictly(starts(result))
    assert result["fidelity"] == 1.0 and result["extra"] == 0.0


def test_recording_cut_short_sang_the_first_chorus_not_the_last():
    lyrics = "\n".join([L1, "Salome, Salome", L2, "Salome, Salome", L3, "Salome, Salome"])
    heard = say(L1, 10.0) + say("Salome Salome", 15.0, 1.0)
    result = align(lyrics, "de", heard, None, 18.0)
    assert [l["state"] for l in result["lines"]] == ["unsure", "unsure", "unsung", "unsung", "unsung", "unsung"]
    assert result["fidelity"] == round(2 / 6, 2)


def test_repeated_line_next_door_is_out_of_the_window():
    # Two identical lines back to back: each is searched up to the middle of the other's
    # nearest word, so neither can land on its twin.
    lyrics = "Salome, Salome\nSalome, Salome\n"
    heard = say("Salome Salome", 10.0, 1.0) + say("Salome Salome", 12.0, 1.0)
    refiner = FakeRefiner([("Salome, Salome", 10.2, 11.8, 0.8), ("Salome, Salome", 12.2, 13.8, 0.8)])
    result = align(lyrics, "de", heard, refiner, 60.0)
    assert starts(result) == [10.2, 12.2]
    assert [(lo, hi) for _, lo, hi in refiner.calls] == [(5.0, 12.5), (11.5, 16.0)]


def test_ad_libs_are_extra():
    heard = say(L1, 10.0) + say("oh yeah yeah na na na", 14.0) + say(L2, 20.0)
    result = align(VERSE, "de", heard, None, 60.0)
    assert result["extra"] == round(6 / 19, 2)
    assert by_index(result)[2]["start"] == 20.0
    assert result["fidelity"] == 0.5


def test_words_made_up_at_the_end_have_no_duration_and_do_not_count():
    credit = [Heard(w, 59.96, 59.96) for w in "Untertitelung des ZDF 2020".split()]
    result = align(VERSE, "de", say(L1, 10.0) + credit, None, 60.0)
    assert result["extra"] == 0.0


def test_backing_lines_are_kept_and_stay_out_of_fidelity():
    lyrics = "Salome, Salome\n(Salome)\n(Mmmh)\nSalome\n"
    heard = say("Salome Salome", 10.0, 1.0) + say("Salome", 13.0, 1.0)
    result = align(lyrics, "de", heard, None, 60.0)
    assert [(l["index"], l["backing"], l["state"]) for l in result["lines"]] == [
        (0, False, "unsure"), (1, True, "unsure"), (2, True, "unsung"), (3, False, "unsung")]
    assert result["lines"][1]["text"] == "(Salome)"
    assert result["fidelity"] == 0.5


def test_instrumental_everything_unsung():
    result = align(VERSE, "de", [], NoRefiner(), 60.0)
    assert [l["state"] for l in result["lines"]] == ["unsung"] * 4
    assert all(l["start"] is None and l["end"] is None and l["heard"] == "" for l in result["lines"])
    assert (result["fidelity"], result["extra"]) == (0.0, 0.0)


def test_foreign_transcript_never_asks_the_refiner():
    # Nothing matched: no thread to hold on to, so no line is fitted into the blue.
    result = align(VERSE, "de", say("Untertitel der Amara.org-Community", 5.0), NoRefiner(), 60.0)
    assert [l["state"] for l in result["lines"]] == ["unsung"] * 4
    assert (result["fidelity"], result["extra"]) == (0.0, 1.0)


def test_times_out_of_order_fall_back_to_the_transcript():
    heard = say(L1, 10.0) + say(L2, 13.0) + say(L3, 16.0)
    # Line 2's fit lands before line 1's: it loses the fit and keeps Whisper's time.
    result = align(VERSE, "de", heard, Scripted([(10.8, 12.5, 0.9), (10.3, 12.0, 0.6), (16.4, 18.0, 0.9)]), 60.0)
    lines = by_index(result)
    assert increasing_strictly(starts(result))
    assert (lines[2]["state"], lines[2]["start"]) == ("unsure", 13.0)
    assert [(lines[k]["state"], lines[k]["start"]) for k in (1, 3)] == [("sure", 10.8), ("sure", 16.4)]
    assert result["fidelity"] == 0.75


def test_times_out_of_order_without_a_usable_fallback_are_spread():
    heard = say(L1, 10.0) + say(L2, 13.0) + say(L3, 16.0)
    # Line 2 fits after line 3, and its Whisper time (13.0) lies before line 1's fit: nothing
    # places it but its neighbours.
    result = align(VERSE, "de", heard, Scripted([(13.1, 13.15, 0.9), (16.0, 16.1, 0.5), (15.5, 17.0, 0.9)]), 60.0)
    lines = by_index(result)
    assert increasing_strictly(starts(result))
    assert (lines[2]["state"], lines[2]["start"]) == ("unsure", 14.3)
    assert [lines[k]["start"] for k in (1, 3)] == [13.1, 15.5]
    assert all(l["start"] <= l["end"] for l in result["lines"] if l["start"] is not None)
    timed = [l for l in result["lines"] if l["start"] is not None]
    assert all(a["end"] <= b["start"] for a, b in zip(timed, timed[1:]))


def test_increasing_keeps_the_heaviest_ordered_selection():
    assert increasing([1.0, 5.0, 2.0, 3.0], [1, 1, 1, 1]) == [True, False, True, True]
    assert increasing([1.0, 5.0, 2.0, 3.0], [1, 9, 1, 1]) == [True, True, False, False]
    assert increasing([1.0, 1.0, 1.01], [1, 2, 1]) == [False, True, False]
    assert increasing([], []) == []


def test_window_reaches_further_back_than_forward_and_stops_at_the_neighbours():
    assert window((10.0, 12.0), None, None, 60.0) == (5.0, 14.0)
    assert window((10.0, 12.0), 9.5, 12.4, 60.0) == (9.5, 12.4)
    assert window((1.0, 59.5), None, None, 60.0) == (0.0, 60.0)
    # A neighbour overlapping the line's own words never cuts into them.
    assert window((10.0, 12.0), 10.5, 11.5, 60.0) == (10.0, 12.0)


def test_inside_only_minds_the_lower_edge():
    assert inside(Fit(10.5, 12.0, 0.1), 10.0)
    assert not inside(Fit(10.05, 12.0, 0.9), 10.0)
    assert inside(Fit(0.0, 2.0, 0.5), 0.0)  # the recording's start is no edge
    assert not inside(None, 10.0)


def test_resume_skips_a_lonely_head_only():
    assert resume([(1.0, 1.02), (1.1, 1.12), (1.2, 1.22)]) is None
    assert resume([(1.0, 1.02), (5.4, 5.42), (5.5, 5.52)]) == 5.4
    assert resume([(1.0, 1.02), (1.1, 1.12), (5.4, 5.42), (5.5, 5.52)]) == 5.4
    # A gap further in is a held note, not a head.
    assert resume([(1.0, 1.02), (1.1, 1.12), (1.2, 1.22), (1.3, 1.32), (1.4, 1.42), (5.4, 5.42)]) is None
    assert resume([(1.0, 1.02)]) is None


def test_agrees_with_either_end_of_the_first_heard_word():
    assert agrees(21.1, (20.0, 21.2)) and agrees(20.2, (20.0, 21.2))
    assert not agrees(20.6, (20.0, 21.2))


def test_empty_lyrics_are_refused():
    with pytest.raises(ValueError):
        align("[Intro]\n\n", "de", [Heard("la", 1.0, 2.0)], None, 60.0)


def test_inline_echo_words_are_not_extra():
    lyrics = "Guten Morgen (guten Morgen)\nDie Tasse warm in meiner Hand\n"
    heard = say("guten Morgen guten Morgen", 10.0) + say("die Tasse warm in meiner Hand", 14.0)
    result = align(lyrics, "de", heard, None, 60.0)
    assert result["extra"] == 0.0
    assert result["lines"][0]["heard"] == "guten morgen guten morgen"
