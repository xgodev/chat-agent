package loader

// Options are the settings of the tenant file.
// @Config
type Options struct {
	// File is the tenant file.
	File string `default:"tenant.json" desc:"tenant file: {\"<tenant name>\": {<command fields>}}"`
}
