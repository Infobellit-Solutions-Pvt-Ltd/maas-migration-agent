# IBM Cloud VPC: 1 VPC, 1 subnet, 1 security group, 2 VSIs

## What gets created

| Resource | Name | Notes |
|---|---|---|
| `ibm_is_vpc` | `<prefix>-vpc` | Auto address prefixes; default SG/ACL/routing table renamed with the prefix |
| `ibm_is_subnet` | `<prefix>-subnet` | One zone (`<region>-1` by default), 256 addresses |
| `ibm_is_security_group` | `<prefix>-sg` | Rules: SSH (TCP 22) from `allowed_ssh_cidrs`, all traffic between members of the group, all outbound |
| `ibm_is_instance` x2 | `<prefix>-vsi-01`, `<prefix>-vsi-02` | `cx2-2x4`, newest available Ubuntu 24.04 stock image |
| `ibm_is_ssh_key` | `<prefix>-ssh-key` | Only if you pass `ssh_public_key`; skipped when you use `existing_ssh_key_name` |

Optional, both **off** by default:
- `create_public_gateway = true` adds a public gateway so the VSIs can reach the internet (package updates).
- `create_floating_ips = true` gives each VSI a public IP so you can SSH in.

Without a floating IP, you reach the VSIs only from inside the VPC (VPN, bastion, Transit Gateway, etc.).

## Requirements

- Terraform >= 1.5 (or OpenTofu)
- IBM provider `IBM-Cloud/ibm` ~> 2.11
- An IBM Cloud API key with VPC Infrastructure Services permissions

## Usage

```bash
export IC_API_KEY="<your IBM Cloud API key>"

cp terraform.tfvars.example terraform.tfvars
# edit terraform.tfvars: allowed_ssh_cidrs and ssh_public_key at minimum

terraform init
terraform plan
terraform apply
```

With `create_floating_ips = true`:

```bash
terraform output ssh_commands
ssh root@<floating-ip>
```

Tear down with `terraform destroy`.

## Notes

- **SSH key already uploaded?** IBM Cloud refuses to upload the same public key twice in a region. Set `existing_ssh_key_name` instead of `ssh_public_key`.
- **Image selection.** The instances use the newest *available* public image whose OS matches `image_os` (`ubuntu-24-04-amd64` by default). Set `image_name` to pin an exact image. `ignore_changes = [image]` stops Terraform from replacing the servers when IBM publishes a new image build.
- **Region and zone.** Set `region`. The zone defaults to `<region>-1`; override it with `zone`.
- **Network ACL.** The subnet uses the VPC's default ACL, which allows all traffic. The security group does the filtering.
