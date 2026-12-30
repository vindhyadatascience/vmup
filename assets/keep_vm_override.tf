# vmup puts this next to main.tf while it applies a change that is not meant to
# replace the VM. Terraform then fails instead of destroying it.
resource "google_compute_instance" "default" {
	lifecycle {
		prevent_destroy = true
	}
}
