package native

// Source identifies an installed image by its verified SHA-256 digest.
// The market serializes activation with removal of the immutable package.
type Source struct {
	Path   string
	SHA256 string
}
