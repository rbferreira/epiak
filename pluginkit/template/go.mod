module example.com/my-epiak-plugin

go 1.24.0

require github.com/rbferreira/epiak/pluginkit v0.0.0

require (
	github.com/tetratelabs/wazero v1.11.0 // indirect
	golang.org/x/sys v0.38.0 // indirect
)

// This line is for the Epiak repository, where the template is built and tested against the kit
// next to it. When you copy the template out, delete it and run:
//
//	go get github.com/rbferreira/epiak/pluginkit@latest
replace github.com/rbferreira/epiak/pluginkit => ../
