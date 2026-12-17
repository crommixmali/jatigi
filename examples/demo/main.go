// Command demo is a small Laravel Go API showing Jatigi: two tenants on
// subdomains, each seeing only its own notes. See README.md.
package main

import (
	laravel "go.laravel.com"

	"app/bootstrap"
)

func main() {
	laravel.Run(bootstrap.Options())
}
