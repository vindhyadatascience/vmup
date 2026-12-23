// Package assets embeds the Terraform templates vmup provisions with, so every
// front end uses the same ones.
package assets

import _ "embed"

// MainTF is the template for a VM and its network.
//
//go:embed main.tf
var MainTF string

// DiskTF is the template for a data disk, protected by prevent_destroy.
//
//go:embed disk.tf
var DiskTF string

// DiskDeletableTF is DiskTF without prevent_destroy, for deleting a disk.
//
//go:embed disk_deletable.tf
var DiskDeletableTF string
