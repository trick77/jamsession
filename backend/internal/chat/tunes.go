package chat

import (
	"fmt"

	"github.com/trick77/jamsession/backend/internal/store"
	"github.com/trick77/jamsession/backend/internal/studio"
	"github.com/trick77/jamsession/backend/internal/workerapi"
)

func tuneByID(th store.Thread, id string) (store.Tune, bool) {
	for _, t := range th.Tunes {
		if id != "" && t.ID == id {
			return t, true
		}
	}
	return store.Tune{}, false
}

// latestTune is the tune of that status dropped last.
func latestTune(th store.Thread, status string) (store.Tune, bool) {
	for i := len(th.Tunes) - 1; i >= 0; i-- {
		if th.Tunes[i].Status == status {
			return th.Tunes[i], true
		}
	}
	return store.Tune{}, false
}

// followed is the tune a recording queued now follows, as the store picks it: the current one, else the last one
// still listened to, for which it waits.
func followed(th store.Thread) (store.Tune, bool) {
	if cur, ok := tuneByID(th, th.Song.TuneID); ok {
		return cur, true
	}
	return latestTune(th, store.TuneListening)
}

// tuneFor is what the studio is told about the song's tune; nil without one.
func (t *turn) tuneFor(th store.Thread) *studio.Tune {
	if tune, ok := followed(th); ok {
		return &studio.Tune{Seconds: tune.Seconds}
	}
	if t.c.tunes.Expected(t.songID) {
		return &studio.Tune{}
	}
	return nil
}

// tuneName names a tune for the model, with its length where that is known.
func tuneName(t store.Tune) string {
	name := fmt.Sprintf("%q", t.Name)
	if t.Seconds > 0 {
		name += ", " + clock(t.Seconds) + " long"
	}
	return name
}

// lies says where the sung line lies against the dropped recording.
func lies(octaves int) string {
	switch {
	case octaves == 0:
		return "sung as high as in it"
	case octaves > 0:
		return fmt.Sprintf("sung %d octave(s) HIGHER than in it (octaves %d)", octaves, octaves)
	}
	return fmt.Sprintf("sung %d octave(s) LOWER than in it (octaves %d)", -octaves, octaves)
}

// tuneLines describe for the model the tune the song follows, and one on its way.
func tuneLines(th store.Thread, arriving bool) [][2]string {
	const label = "Tune"
	var out [][2]string
	cur, hasCur := tuneByID(th, th.Song.TuneID)
	next, hasNext := latestTune(th, store.TuneListening)
	switch {
	case hasCur:
		out = append(out, [2]string{label, tuneName(cur) + "; new recordings follow its melody, " + lies(cur.Octaves)})
		if hasNext {
			out = append(out, [2]string{"Newer tune", tuneName(next) +
				"; the app is still listening to it, then it takes the place of the other"})
		}
	case hasNext:
		out = append(out, [2]string{label, tuneName(next) +
			"; the app is still listening to it. A recording waits for that and then follows its melody"})
	default:
		if ready, ok := latestTune(th, store.TuneReady); ok {
			out = append(out, [2]string{label, "none followed; there is " + tuneName(ready) + ", taken off the song"})
		} else if n := len(th.Tunes); n > 0 && th.Tunes[n-1].Status == store.TuneFailed {
			out = append(out, [2]string{label, "none; the app could not listen to " + tuneName(th.Tunes[n-1])})
		}
	}
	if arriving {
		out = append(out, [2]string{"Tune just being dropped", "a recording of an existing song is arriving; " +
			"recordings follow its melody once the app has listened to it"})
	}
	if len(out) == 0 {
		out = append(out, [2]string{label, "none"})
	}
	return out
}

// otherTune says how a recording's tune differs from the one the song follows now; "" when it does not. A
// recording that waits for a tune still listened to is no different: that tune is about to be the song's.
func otherTune(th store.Thread, r store.Recording) string {
	if r.TuneID == th.Song.TuneID {
		// A queued recording takes the octaves as they are when it starts.
		if t, ok := tuneByID(th, r.TuneID); ok && r.Status != store.RecordingQueued && r.TuneOctaves != t.Octaves {
			return "sung higher or lower than the tune is set to now"
		}
		return ""
	}
	if t, ok := tuneByID(th, r.TuneID); ok && t.Status == store.TuneListening {
		return ""
	}
	switch {
	case r.TuneID == "":
		return "made without the tune the song follows now"
	case th.Song.TuneID == "":
		return "made after a tune the song no longer follows"
	}
	return "made after another tune than the song follows now"
}

// startsWith says of a recording just queued which tune it follows and what it waits for; "" without one.
func startsWith(th store.Thread) string {
	tune, ok := followed(th)
	switch {
	case !ok:
		return ""
	case tune.Status == store.TuneListening:
		return fmt.Sprintf(" It follows the melody of %q and starts by itself once the app has listened to that, which "+
			"takes some minutes more; tell the person so.", tune.Name)
	}
	return fmt.Sprintf(" It follows the melody of %q.", tune.Name)
}

// awaitTune waits for a tune that is just being dropped, so that the recording asked for next follows it, and reads
// the song again. The listener bounds the wait.
func (t *turn) awaitTune() (store.Thread, error) {
	if err := t.c.tunes.Await(t.ctx, t.songID); err != nil {
		return store.Thread{}, err
	}
	return t.c.store.Thread(t.ctx, t.songID)
}

// stillArriving refuses for a tune that is on its way and cannot be changed yet.
func stillArriving() string {
	return refusal("the app is still listening to the tune; this can be done once that is over. Tell the person to " +
		"ask again in a few minutes")
}

// moveMelody moves the sung line of the current tune by whole octaves.
func (t *turn) moveMelody(octaves int) (string, error) {
	if octaves < -workerapi.MaxOctaves || octaves > workerapi.MaxOctaves {
		return refusal("octaves goes from %d to %d; the voice cannot be moved further", -workerapi.MaxOctaves, workerapi.MaxOctaves), nil
	}
	th, err := t.c.store.Thread(t.ctx, t.songID)
	if err != nil {
		return "", err
	}
	cur, ok := tuneByID(th, th.Song.TuneID)
	if !ok {
		if _, waits := followed(th); waits || t.c.tunes.Expected(t.songID) {
			return stillArriving(), nil
		}
		return refusal("the song follows no tune. How high it is sung is then part of the style (%s)", toolChangeStyle), nil
	}
	if cur.Octaves == octaves {
		return fmt.Sprintf("Nothing changed: the melody is already %s.", lies(octaves)), nil
	}
	if err := t.c.store.SetTuneOctaves(t.ctx, t.songID, cur.ID, octaves); err != nil {
		return "", err
	}
	t.changed()
	return fmt.Sprintf("The melody is now %s. It counts at once, for recordings started from now on; nothing was recorded.",
		lies(octaves)), nil
}

// followTune takes the tune off the song, or puts the last one back.
func (t *turn) followTune(follow bool) (string, error) {
	th, err := t.c.store.Thread(t.ctx, t.songID)
	if err != nil {
		return "", err
	}
	cur, hasCur := tuneByID(th, th.Song.TuneID)
	_, listening := latestTune(th, store.TuneListening)
	if !follow {
		if !hasCur && !listening {
			if t.c.tunes.Expected(t.songID) {
				return stillArriving(), nil
			}
			return "Nothing changed: the song follows no tune.", nil
		}
		// Before the listening ends: the recordings that wait for that then follow what the song has.
		if hasCur {
			if err := t.c.store.UseNoTune(t.ctx, t.songID); err != nil {
				return "", err
			}
		}
		// Also one still listened to: it would take the song over when it is done.
		if listening {
			if err := t.c.tunes.Cancel(t.ctx, t.songID, ""); err != nil {
				return "", err
			}
		}
		t.changed()
		return fmt.Sprintf("The song no longer follows a tune; recordings started from now on make up their own melody. "+
			"Nothing was recorded: when the person asked for a recording without it, call %s now.", toolRecord), nil
	}
	switch ready, ok := latestTune(th, store.TuneReady); {
	case hasCur:
		return fmt.Sprintf("Nothing changed: the song already follows %q.", cur.Name), nil
	case listening || t.c.tunes.Expected(t.songID):
		return "Nothing changed: the app is still listening to the tune; the song follows it by itself once that is over.", nil
	case !ok:
		return refusal("there is no tune. Tell the person to drop an audio file of a song on this page; its melody is " +
			"then followed"), nil
	default:
		if err := t.c.store.UseTune(t.ctx, t.songID, ready.ID); err != nil {
			return "", err
		}
		t.changed()
		return fmt.Sprintf("The song follows the melody of %q again, for recordings started from now on; nothing was recorded.",
			ready.Name), nil
	}
}
