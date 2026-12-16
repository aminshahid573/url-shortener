terraform {
  required_version = ">= 1.10"

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = ">= 6.59, < 7.0"
    }
    random = {
      source  = "hashicorp/random"
      version = "~> 3.7"
    }
  }

  # State is kept in S3 with a lock file next to it. The bucket is passed
  # at init time, see backend.hcl.example.
  backend "s3" {}
}
