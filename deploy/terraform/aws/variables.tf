variable "region" {
  description = "AWS region to deploy into."
  type        = string
  default     = "eu-west-1"
}

variable "environment" {
  description = "Environment name, used in tags."
  type        = string
  default     = "production"
}

variable "name" {
  description = "Prefix for resource names."
  type        = string
  default     = "url-shortener"

  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{1,30}[a-z0-9]$", var.name))
    error_message = "name must be 3 to 32 lowercase letters, digits and hyphens."
  }
}

variable "vpc_cidr" {
  description = "Address range of the VPC. Subnets are carved out of it for three availability zones."
  type        = string
  default     = "10.20.0.0/16"

  validation {
    condition     = can(cidrnetmask(var.vpc_cidr)) && tonumber(split("/", var.vpc_cidr)[1]) <= 16
    error_message = "vpc_cidr must be a valid IPv4 CIDR block of /16 or larger."
  }
}

variable "kubernetes_version" {
  description = "EKS Kubernetes version."
  type        = string
  default     = "1.34"
}

variable "cluster_endpoint_public_access_cidrs" {
  description = "Networks allowed to reach the Kubernetes API from the internet, for example your office or VPN egress addresses."
  type        = list(string)

  validation {
    condition     = length(var.cluster_endpoint_public_access_cidrs) > 0 && alltrue([for c in var.cluster_endpoint_public_access_cidrs : can(cidrnetmask(c)) && c != "0.0.0.0/0"])
    error_message = "List at least one CIDR block, and not 0.0.0.0/0."
  }
}

variable "node_instance_types" {
  description = "Instance types for the worker nodes. The image is built for arm64 and amd64."
  type        = list(string)
  default     = ["m7g.large"]
}

variable "node_ami_type" {
  description = "AMI type of the worker nodes; it must match the instance architecture."
  type        = string
  default     = "AL2023_ARM_64_STANDARD"
}

variable "node_min_size" {
  description = "Minimum number of worker nodes."
  type        = number
  default     = 2
}

variable "node_max_size" {
  description = "Maximum number of worker nodes."
  type        = number
  default     = 6
}

variable "node_desired_size" {
  description = "Number of worker nodes to start with. Later changes are ignored by EKS once an autoscaler manages the group."
  type        = number
  default     = 3
}

variable "postgres_major_version" {
  description = "PostgreSQL major version. RDS applies minor upgrades automatically."
  type        = string
  default     = "17"
}

variable "db_instance_class" {
  description = "RDS instance class."
  type        = string
  default     = "db.t4g.medium"
}

variable "db_allocated_storage" {
  description = "Initial database storage in GiB."
  type        = number
  default     = 20
}

variable "db_max_allocated_storage" {
  description = "Storage autoscaling limit in GiB."
  type        = number
  default     = 200
}

variable "db_multi_az" {
  description = "Keep a standby database in a second availability zone."
  type        = bool
  default     = true
}

variable "valkey_version" {
  description = "Valkey engine version for ElastiCache."
  type        = string
  default     = "8.0"
}

variable "cache_node_type" {
  description = "ElastiCache node type. Two nodes are created, a primary and a replica."
  type        = string
  default     = "cache.t4g.small"
}

variable "deletion_protection" {
  description = "Protect the database from being deleted. Turn off only to tear the environment down."
  type        = bool
  default     = true
}
