data "aws_availability_zones" "available" {
  filter {
    name   = "opt-in-status"
    values = ["opt-in-not-required"]
  }
}

locals {
  azs = slice(data.aws_availability_zones.available.names, 0, 3)
}

# Private /20 subnets for the nodes and pods, and /24 subnets for load
# balancers, the EKS control plane, the database and the cache.
module "vpc" {
  source  = "terraform-aws-modules/vpc/aws"
  version = "~> 6.9"

  name = var.name
  cidr = var.vpc_cidr

  azs                 = local.azs
  private_subnets     = [for i in range(length(local.azs)) : cidrsubnet(var.vpc_cidr, 4, i)]
  public_subnets      = [for i in range(length(local.azs)) : cidrsubnet(var.vpc_cidr, 8, i + 48)]
  intra_subnets       = [for i in range(length(local.azs)) : cidrsubnet(var.vpc_cidr, 8, i + 52)]
  database_subnets    = [for i in range(length(local.azs)) : cidrsubnet(var.vpc_cidr, 8, i + 56)]
  elasticache_subnets = [for i in range(length(local.azs)) : cidrsubnet(var.vpc_cidr, 8, i + 60)]

  create_database_subnet_group    = true
  create_elasticache_subnet_group = true

  # One NAT gateway per zone, so losing a zone does not cut the others off.
  enable_nat_gateway     = true
  one_nat_gateway_per_az = true
  enable_dns_hostnames   = true

  enable_flow_log                                 = true
  create_flow_log_cloudwatch_log_group            = true
  create_flow_log_cloudwatch_iam_role             = true
  flow_log_max_aggregation_interval               = 60
  flow_log_cloudwatch_log_group_retention_in_days = 90

  public_subnet_tags = {
    "kubernetes.io/role/elb" = 1
  }
  private_subnet_tags = {
    "kubernetes.io/role/internal-elb" = 1
  }
}
