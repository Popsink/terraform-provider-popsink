# --- Popsink ---

variable "popsink_base_url" {
  description = "The data-plane API URL: the Helm value ingressUrl followed by /api."
  type        = string

  validation {
    condition     = endswith(var.popsink_base_url, "/api")
    error_message = "popsink_base_url must end in /api (for example https://popsink.example.com/api)."
  }
}

variable "popsink_ca_certificate_file" {
  description = "A PEM file with the CA that issued the data-plane ingress's certificate, when it is a private CA; null to rely on the system's trusted roots."
  type        = string
  default     = null
}

variable "environment_name" {
  description = "The environment created in the control-plane, on which the API key has the admin role."
  type        = string
}

variable "team_name" {
  description = "The team Terraform creates to own the pipeline's connectors."
  type        = string
  default     = "erp-replication"
}

variable "run" {
  description = "Run the connector workers. Leave false for the first apply, so subscribing every table restarts nothing, then set it to true."
  type        = bool
  default     = false
}

# --- Azure ---

variable "azure_subscription_id" {
  description = "The Azure subscription that holds the Key Vault."
  type        = string
}

variable "key_vault_name" {
  description = "The Key Vault that holds the pipeline's credentials."
  type        = string
}

variable "key_vault_resource_group" {
  description = "The resource group of the Key Vault."
  type        = string
}

variable "kubeconfig_path" {
  description = "The kubeconfig that reaches the AKS cluster running the data-plane."
  type        = string
  default     = "~/.kube/config"
}

variable "kubeconfig_context" {
  description = "The kubeconfig context of that cluster; null for the current context."
  type        = string
  default     = null
}

variable "popsink_namespace" {
  description = "The namespace the data-plane is installed in; its connector workers run there too."
  type        = string
  default     = "popsink"
}

variable "cluster_secret_store" {
  description = "The External Secrets ClusterSecretStore that reads the Key Vault (k8s/cluster-secret-store.yaml)."
  type        = string
  default     = "azure-key-vault"
}

# --- IBM i source ---

variable "ibmi_host" {
  description = "Host name of the IBM i, as reached from the AKS cluster."
  type        = string
}

variable "ibmi_user" {
  description = "The IBM i user profile Popsink connects as."
  type        = string
  default     = "POPSINK"
}

variable "ibmi_library" {
  description = "The library whose tables are captured."
  type        = string
}

variable "ibmi_tables" {
  description = "The tables of that library to capture and deliver, as spelled on the IBM i (upper case)."
  type        = set(string)
}

# --- MongoDB source ---

variable "mongo_connection_string" {
  description = "MongoDB connection string, without credentials (the data-plane refuses them there)."
  type        = string
}

variable "mongo_user" {
  description = "The MongoDB user Popsink connects as."
  type        = string
  default     = "popsink"
}

variable "mongo_database" {
  description = "The database whose collections are captured."
  type        = string
}

variable "mongo_collections" {
  description = "The collections to capture, each with its columns (_id included) and their types: string, int32, int64, double, bool, timestamp, binary, objectid or json."
  type        = map(map(string))
}

# --- Iceberg target: Snowflake Open Catalog on ADLS ---

variable "iceberg_catalog_uri" {
  description = "The Snowflake Open Catalog REST endpoint, https://<org>-<account>.snowflakecomputing.com/polaris/api/catalog."
  type        = string
}

variable "iceberg_catalog_name" {
  description = "The Open Catalog catalog the tables are registered in (the Iceberg warehouse)."
  type        = string
}

variable "iceberg_namespace" {
  description = "The namespace the tables are created in."
  type        = string
  default     = "bronze"
}

variable "iceberg_oauth2_client_id" {
  description = "Client id of the Open Catalog service connection."
  type        = string
}

variable "iceberg_principal_role" {
  description = "The Open Catalog principal role the service connection uses."
  type        = string
  default     = "ALL"
}

variable "adls_account_name" {
  description = "The ADLS Gen2 storage account the data files are written to."
  type        = string
}

variable "adls_tenant_id" {
  description = "Entra ID tenant of the service principal that writes to ADLS."
  type        = string
}

variable "adls_client_id" {
  description = "Client id of the service principal that writes to ADLS."
  type        = string
}

# --- Key Vault secret names ---

variable "key_vault_secrets" {
  description = "The names of the Key Vault secrets that hold each credential."
  type = object({
    ibmi_password                = string
    mongo_password               = string
    iceberg_oauth2_client_secret = string
    adls_client_secret           = string
  })
  default = {
    ibmi_password                = "popsink-ibmi-password"
    mongo_password               = "popsink-mongo-password"
    iceberg_oauth2_client_secret = "popsink-open-catalog-client-secret"
    adls_client_secret           = "popsink-adls-client-secret"
  }
}

variable "mongo_password_version" {
  description = "Increment to send the MongoDB password again after rotating it in Key Vault: Terraform cannot see a change to a write-only value."
  type        = number
  default     = 1
}
