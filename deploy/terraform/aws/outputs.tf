output "region" {
  description = "AWS region of the deployment."
  value       = var.region
}

output "cluster_name" {
  description = "Name of the EKS cluster."
  value       = module.eks.cluster_name
}

output "configure_kubectl" {
  description = "Command that adds the cluster to your kubeconfig."
  value       = "aws eks update-kubeconfig --region ${var.region} --name ${module.eks.cluster_name}"
}

output "database_endpoint" {
  description = "Host and port of the PostgreSQL primary."
  value       = aws_db_instance.main.endpoint
}

output "database_name" {
  description = "Name of the application database."
  value       = aws_db_instance.main.db_name
}

output "database_master_secret_arn" {
  description = "Secrets Manager secret holding the database username and password."
  value       = aws_db_instance.main.master_user_secret[0].secret_arn
}

output "app_secret_arn" {
  description = "Secrets Manager secret holding REDIS_URL."
  value       = aws_secretsmanager_secret.app.arn
}
