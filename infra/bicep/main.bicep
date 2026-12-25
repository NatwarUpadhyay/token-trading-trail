// Token Trading Trail: collector + web on Azure Container Apps,
// with Azure Cache for Redis and PostgreSQL Flexible Server.
// Static web front end can be hosted anywhere; this template runs the API side.

targetScope = 'resourceGroup'

@description('Short prefix for all resource names.')
@minLength(3)
@maxLength(10)
param namePrefix string = 'ttt'

param location string = resourceGroup().location

@description('Collector container image.')
param collectorImage string = 'ghcr.io/natwarupadhyay/ttt-collector:latest'

@description('Admin password for PostgreSQL (16+ chars).')
@secure()
param postgresAdminPassword string

var suffix = uniqueString(resourceGroup().id)
var collectorName = '${namePrefix}-collector'
var redisName = '${namePrefix}-redis-${suffix}'
var pgName = '${namePrefix}-pg-${suffix}'

resource logs 'Microsoft.OperationalInsights/workspaces@2023-09-01' = {
  name: '${namePrefix}-logs'
  location: location
  properties: {
    sku: { name: 'PerGB2018' }
    retentionInDays: 30
  }
}

resource redis 'Microsoft.Cache/redis@2023-08-01' = {
  name: redisName
  location: location
  properties: {
    sku: { name: 'Basic', family: 'C', capacity: 0 }
    enableNonSslPort: false
    minimumTlsVersion: '1.2'
  }
}

resource pg 'Microsoft.DBforPostgreSQL/flexibleServers@2023-12-01-preview' = {
  name: pgName
  location: location
  sku: { name: 'Standard_B1ms', tier: 'Burstable' }
  properties: {
    version: '16'
    storage: { storageSizeGB: 32 }
    administratorLogin: 'tttadmin'
    administratorLoginPassword: postgresAdminPassword
  }
}

resource pgAllowAzure 'Microsoft.DBforPostgreSQL/flexibleServers/firewallRules@2023-12-01-preview' = {
  parent: pg
  name: 'AllowAzureServices'
  properties: {
    startIpAddress: '0.0.0.0'
    endIpAddress: '0.0.0.0'
  }
}

resource database 'Microsoft.DBforPostgreSQL/flexibleServers/databases@2023-12-01-preview' = {
  parent: pg
  name: 'ttt'
  properties: { charset: 'UTF8', collation: 'en_US.utf8' }
}

resource env 'Microsoft.App/managedEnvironments@2024-03-01' = {
  name: '${namePrefix}-env'
  location: location
  properties: {
    appLogsConfiguration: {
      destination: 'log-analytics'
      logAnalyticsConfiguration: {
        customerId: logs.properties.customerId
        sharedKey: logs.listKeys().primarySharedKey
      }
    }
  }
}

resource collector 'Microsoft.App/containerApps@2024-03-01' = {
  name: collectorName
  location: location
  identity: { type: 'SystemAssigned' }
  dependsOn: [database, pgAllowAzure]
  properties: {
    managedEnvironmentId: env.id
    configuration: {
      ingress: { external: true, targetPort: 8080, transport: 'http' }
      secrets: [
        { name: 'redis-url', value: 'rediss://:${redis.listKeys().primaryKey}@${redis.properties.hostName}:6380/0' }
        { name: 'database-url', value: 'postgres://tttadmin:${postgresAdminPassword}@${pg.properties.fullyQualifiedDomainName}:5432/ttt?sslmode=require' }
      ]
    }
    template: {
      containers: [
        {
          name: 'collector'
          image: collectorImage
          resources: { cpu: json('0.25'), memory: '0.5Gi' }
          env: [
            { name: 'REDIS_URL', secretRef: 'redis-url' }
            { name: 'DATABASE_URL', secretRef: 'database-url' }
            { name: 'PORT', value: '8080' }
          ]
          probes: [
            { type: 'Liveness', httpGet: { path: '/healthz', port: 8080 }, periodSeconds: 30 }
            { type: 'Readiness', httpGet: { path: '/healthz', port: 8080 }, periodSeconds: 10 }
          ]
        }
      ]
      scale: { minReplicas: 0, maxReplicas: 3 }
    }
  }
}

output collectorUrl string = 'https://${collector.properties.configuration.ingress.fqdn}'
output postgresHost string = pg.properties.fullyQualifiedDomainName
output redisHost string = redis.properties.hostName
