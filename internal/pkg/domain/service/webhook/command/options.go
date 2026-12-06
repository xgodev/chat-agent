package command

// Options are the knobs of the /webhook command.
// @Config
type Options struct {
	PublicURL string `default:"http://localhost:8080" desc:"public https URL of the bot, where systems post to /webhook"`
}
