module github.com/crommixmali/jatigi/laravel

go 1.27

require (
	github.com/crommixmali/jatigi v0.0.0
	github.com/crommixmali/jatigi/pgstore v0.0.0
	go.laravel.com v0.2.0 // run: go get go.laravel.com@latest
)

// Development only: use the modules from this repository. Remove when the
// core and pgstore are tagged and require those versions instead.
replace (
	github.com/crommixmali/jatigi => ../
	github.com/crommixmali/jatigi/pgstore => ../pgstore
)
