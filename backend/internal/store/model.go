package store

import "time"

// Song is one song. A placeholder until the chat lands: what a song holds (lyrics versions, covers, takes) is not
// modelled yet.
//
// Table: songs
type Song struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// CreatedAt is stored as Unix milliseconds.
	CreatedAt time.Time `json:"createdAt"`
}
