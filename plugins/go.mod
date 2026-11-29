module github.com/rbferreira/epiak/plugins

go 1.24.0

require github.com/rbferreira/epiak/pluginkit v0.0.0

require (
	github.com/tetratelabs/wazero v1.11.0 // indirect
	golang.org/x/sys v0.38.0 // indirect
)

// The official plugins are built and tested against the kit next to them, as the template is. Anyone
// copying one of them out of the repository deletes this line and runs
//
//	go get github.com/rbferreira/epiak/pluginkit@latest
replace github.com/rbferreira/epiak/pluginkit => ../pluginkit
