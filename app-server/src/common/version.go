package common

// Version is the product's release: the app server, the web app it serves and
// the daemon builds in its downloads folder are one version, built together
// from the repository's VERSION file, which the image build bakes in here and
// into each daemon build. A Device whose own version differs updates to the
// builds this app server serves. Empty when running from source without one,
// and then nothing is said and no Device updates.
var Version string
