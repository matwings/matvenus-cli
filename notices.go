package cli

import _ "embed"

// LicenseText is the MIT license text governing the MatwingsVenus Open Platform CLI.
//
//go:embed LICENSE
var LicenseText string

// ThirdPartyNoticesText contains the copyright and license notices for statically linked dependencies.
//
//go:embed THIRD_PARTY_NOTICES.txt
var ThirdPartyNoticesText string
