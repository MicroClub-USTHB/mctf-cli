package rctf

// Challenge is an rCTF challenge as returned and accepted by the admin
// API (/api/v1/admin/challs). rCTF has no hidden state and accepts a
// single flag per challenge.
type Challenge struct {
	ID               string          `json:"id"`
	Name             string          `json:"name"`
	Author           string          `json:"author"`
	Description      string          `json:"description"`
	Category         string          `json:"category"`
	Flag             string          `json:"flag"`
	Points           Points          `json:"points"`
	TiebreakEligible bool            `json:"tiebreakEligible"`
	Files            []ChallengeFile `json:"files"`
}

// Points bounds the dynamic score. min == max gives a static score.
type Points struct {
	Max int `json:"max"`
	Min int `json:"min"`
}

// ChallengeFile is a downloadable asset link attached to an rCTF challenge.
type ChallengeFile struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// Response is the standard envelope rCTF returns for API calls.
type Response[T any] struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
	Data    T      `json:"data,omitempty"`
}

// uploadQuery asks whether rCTF already stores a file.
type uploadQuery struct {
	SHA256 string `json:"sha256"`
	Name   string `json:"name"`
}

// uploadItem is one file to store; Data is a data: URI.
type uploadItem struct {
	Name string `json:"name"`
	Data string `json:"data"`
}
