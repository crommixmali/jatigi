module app

go 1.27

require (
	github.com/crommixmali/jatigi v0.0.0
	github.com/crommixmali/jatigi/laravel v0.0.0
	github.com/crommixmali/jatigi/pgstore v0.0.0
	go.laravel.com v0.2.0 // run: go get go.laravel.com@latest
)

// The demo uses the Jatigi modules from this repository.
replace (
	github.com/crommixmali/jatigi => ../../
	github.com/crommixmali/jatigi/laravel => ../../laravel
	github.com/crommixmali/jatigi/pgstore => ../../pgstore
)
