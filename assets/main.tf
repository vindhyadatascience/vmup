variable "username" {
	description = "Your GCP username (the part before the @ in your email)"
}

variable "user-domain" {
	description = "Email domain used to grant IAP tunnel access (the part after the @)."
}

variable "password" {
	description = "Configure your user account password (optional)"
}

variable "project-id" {
	description = "Which GCP project ID to create the instance within."
}

variable "vm-name" {
	description = "Name for the VM instance, must be all lowercase with no underscores"
}

variable "image" {
	description = "Name of the source image to boot from (within image-project)."
}

variable "image-project" {
	description = "GCP project that hosts the source image (e.g. debian-cloud, or your own image project)."
}

variable "region" {
	default = "us-central1"
}

variable "zone" {
	default = "us-central1-a"
}

variable "machine-type" {
	default = "e2-highmem-2"
}

variable "boot-disk-size" {
	default = "20"
	type = number
}

variable "timestamp" {
	description = "Timestamp for assigning instance id and static address name."
}

variable "port-mapping" {
	description = "Comma-separated list of port mappings in local:remote format."
	default = "8787:8787"
}

variable "port-labels" {
	description = "What the user calls the ports, as comma-separated local:label. Only vmup uses it."
	default = ""
}

variable "tailscale-secret" {
	default     = ""
	description = "Secret Manager secret the VM joins a tailnet with, as projects/PROJECT/secrets/NAME; empty for no Tailscale."
}

locals {
	tailscale = var.tailscale-secret != ""
	secret    = local.tailscale ? split("/", var.tailscale-secret) : ["", "", "", ""]

	# Runs at every boot, and joins if the VM is not in the tailnet: at the first
	# boot, and when the tailnet has forgotten it after a long stop.
	join_tailnet = <<-EOF

		# Join the tailnet
		(
		umask 077
		metadata=http://169.254.169.254/computeMetadata/v1
		key=/run/tailscale-auth-key
		trap 'rm -f $key' EXIT

		# Only this script needs the VM's service account, not containers.
		if systemctl start docker 2>/dev/null; then
			rule="DOCKER-USER -d 169.254.169.254 -p tcp --dport 80 -j REJECT"
			iptables -C $rule 2>/dev/null || iptables -I $rule || echo "tailscale: containers can reach the metadata server"
		fi

		command -v tailscale >/dev/null || curl -fsSL https://tailscale.com/install.sh | sh
		systemctl enable --now tailscaled

		joined() { tailscale status --json 2>/dev/null | grep -q '"BackendState": *"Running"'; }
		for i in $(seq 10); do joined && exit; sleep 2; done

		# The right to read the secret can take minutes to arrive.
		for i in $(seq 30); do
			token=$(curl -fsS -H "Metadata-Flavor: Google" $metadata/instance/service-accounts/default/token | sed -n 's/.*"access_token" *: *"\([^"]*\)".*/\1/p')
			curl -fsS -H @<(printf 'Authorization: Bearer %s' "$token") https://secretmanager.googleapis.com/v1/${var.tailscale-secret}/versions/latest:access |
				sed -n 's/.*"data" *: *"\([^"]*\)".*/\1/p' | tr '_-' '/+' | base64 -d | tr -d '\r\n' > $key
			# An OAuth client's secret takes options, an auth key has its own.
			if grep -q '^tskey-client-' $key; then
				printf '?ephemeral=true&preauthorized=true' >> $key
			fi
			if [ -s $key ] && tailscale up --auth-key=file:$key --advertise-tags=tag:vmup --timeout=60s; then
				# Or a crash would make it a new machine, with another name.
				sync
				echo "tailscale: joined"
				exit
			fi
			sleep 10
		done
		echo "tailscale: could not join the tailnet; the VM tries again when it next starts"
		)
	EOF
}

locals {
	# Runs at every boot, last because it can take minutes.
	update_system = <<-EOF

		# Update the system
		(
		# A new VM is reset once, seconds after its first boot (see
		# restart_instance), which must not interrupt an update.
		booted=/var/lib/vmup-booted
		if [ ! -e $booted ]; then
			touch $booted
			sync
			sleep 180
		fi
		# Nobody is there to answer questions; changed settings are kept.
		export DEBIAN_FRONTEND=noninteractive
		dpkg --configure -a --force-confdef --force-confold
		apt-get -o DPkg::Lock::Timeout=600 update &&
			apt-get -y -o DPkg::Lock::Timeout=600 -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold dist-upgrade &&
			echo "updates: done"
		)
	EOF
}

provider "google" {
	project = var.project-id
	region = var.region
	zone = var.zone
}

resource "google_compute_network" "vpc" {
	name                    = "vpc-${var.timestamp}"
	auto_create_subnetworks = false
}

resource "google_compute_subnetwork" "instance_subnet" {
	name          = "subnet-${var.timestamp}"
	ip_cidr_range = "10.10.0.0/24"
	region        = var.region
	network       = google_compute_network.vpc.self_link
}

resource "google_compute_instance" "default" {
	name                      = var.vm-name
	machine_type              = var.machine-type
	allow_stopping_for_update = true

	boot_disk {
		auto_delete = true
		device_name = "boot"
		mode = "READ_WRITE"

		initialize_params {
			image = "projects/${var.image-project}/global/images/${var.image}"
			size  = var.boot-disk-size
		}
	}

	network_interface {
		network    = google_compute_network.vpc.self_link
		subnetwork = google_compute_subnetwork.instance_subnet.self_link
	}

	metadata = {
		startup-script = join("", [<<-EOF
		#!/bin/bash
		# Add user to docker group
		sudo usermod -aG docker ${var.username}

		# Generate temporary password for user
		echo "Username=${var.username}" > /home/${var.username}/.env
		echo "Password=${var.password}" >> /home/${var.username}/.env
		echo "${var.username}:${var.password}" | sudo chpasswd
		EOF
		, local.tailscale ? local.join_tailnet : "", local.update_system])
	}

	# Only for reading the secret. Without one the VM has no service account.
	dynamic "service_account" {
		for_each = google_service_account.vm
		content {
			email  = service_account.value.email
			scopes = ["cloud-platform"]
		}
	}

	tags = ["http-server", "https-server"]
}

resource "google_service_account" "vm" {
	count        = local.tailscale ? 1 : 0
	account_id   = "vmup-${var.timestamp}"
	display_name = "vmup VM ${var.vm-name}"
}

resource "google_secret_manager_secret_iam_member" "tailscale" {
	count     = local.tailscale ? 1 : 0
	project   = local.secret[1]
	secret_id = local.secret[3]
	role      = "roles/secretmanager.secretAccessor"
	member    = "serviceAccount:${google_service_account.vm[0].email}"
}

resource "google_compute_firewall" "allow-web" {
	name    = "allow-web-${var.timestamp}"
	network = google_compute_network.vpc.self_link

	allow {
		protocol = "tcp"
		ports    = ["80", "443", "2000-2999", "8000-9999"]
	}

	target_tags   = ["http-server", "https-server"]
	source_ranges = ["35.235.240.0/20"]
}

resource "google_compute_firewall" "allow-ssh-ingress-from-iap" {
	name      = "allow-ssh-ingress-from-iap-${var.timestamp}"
	network   = google_compute_network.vpc.self_link
	direction = "INGRESS"
	allow {
		protocol = "tcp"
		ports    = ["22"]
	}
	source_ranges = ["35.235.240.0/20"]
}

resource "google_compute_router" "nat_router" {
	name    = "nat-router-${var.timestamp}"
	network = google_compute_network.vpc.self_link
	region  = var.region
}

resource "google_compute_router_nat" "nat_config" {
	name                               = "nat-config-${var.timestamp}"
	router                             = google_compute_router.nat_router.name
	region                             = var.region
	nat_ip_allocate_option             = "AUTO_ONLY"
	source_subnetwork_ip_ranges_to_nat = "LIST_OF_SUBNETWORKS"

	subnetwork {
		name                    = google_compute_subnetwork.instance_subnet.self_link
		source_ip_ranges_to_nat = ["ALL_IP_RANGES"]
	}
}

resource "null_resource" "restart_instance" {
	depends_on = [google_compute_instance.default]

	provisioner "local-exec" {
		command = "gcloud compute instances reset ${google_compute_instance.default.name} --project=${var.project-id} --zone=${google_compute_instance.default.zone}"
	}
}

resource "google_project_service" "iap_api" {
	project            = var.project-id
	service            = "iap.googleapis.com"
	disable_on_destroy = false
}

resource "google_iap_tunnel_instance_iam_binding" "rstudio_iap_tunnel" {
	project  = var.project-id
	zone     = var.zone
	instance = google_compute_instance.default.name
	role     = "roles/iap.tunnelResourceAccessor"
	members  = ["user:${var.username}@${var.user-domain}"]
}
