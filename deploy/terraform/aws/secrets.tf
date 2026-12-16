# Settings the pods need that Terraform knows in full. DATABASE_URL is not
# here because the database password is managed by RDS; see README.md.
resource "aws_secretsmanager_secret" "app" {
  name_prefix             = "${var.name}/app-"
  description             = "Connection settings for the url-shortener pods"
  recovery_window_in_days = 7
}

resource "aws_secretsmanager_secret_version" "app" {
  secret_id = aws_secretsmanager_secret.app.id
  secret_string = jsonencode({
    REDIS_URL = "rediss://:${random_password.cache_auth.result}@${aws_elasticache_replication_group.main.primary_endpoint_address}:${aws_elasticache_replication_group.main.port}/0"
  })
}
