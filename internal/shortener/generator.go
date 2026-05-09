package shortener

type Generator interface {
	Generate(longURL string, userID int64) (string, error)
}
