package api

// The keys of the JSON the API answers with. A handler's map says them, the
// document says them under the same names, and a query parameter is named
// after the field it filters: each is written once, here.
const (
	keyBundle      = "bundle"
	keyPath        = "path"
	keyStatus      = "status"
	keyTitle       = "title"
	keyVersion     = "version"
	keyDescription = "description"
	keyName        = "name"
	keyLogin       = "login"
	keyRole        = "role"
	keyBundles     = "bundles"
)
