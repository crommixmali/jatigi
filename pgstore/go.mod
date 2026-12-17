module github.com/crommixmali/jatigi/pgstore

go 1.22

require github.com/crommixmali/jatigi v0.0.0

// Development only: use the core from this repository. Remove when the core
// is tagged (v0.1.0) and require that version instead.
replace github.com/crommixmali/jatigi => ../
