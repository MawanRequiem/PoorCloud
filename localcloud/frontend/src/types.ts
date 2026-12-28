import type { projects } from "../wailsjs/go/models";

export interface ProjectState {
  projectID: string;
  runID?: string;
  revision: number;
  configRevision: number;
  deployment?: {operationID:string; deploymentID:string; url:string; status:string; error?:string};
  name: string;
  version: string;
  framework: string;
  port: number;
  tunnelURL: string;
  tunnelStatus: string;
  status: string;
  processStatus: string;
  healthStatus: string;
  publishingStatus: string;
  limitsStatus: string;
  frontendStatus: string;
  ramMB: number;
  ramAvailable?: boolean;
  cpuPercent: number;
  cpuAvailable?: boolean;
  memoryLimitMB: number;
  cpuCores?: number;
  runtime: string;
  scriptName: string;
  projectPath: string;
  devCommand: string;
  hasNode: boolean;
  hasBun: boolean;
  needsAttention?: boolean;
  attentionReason?: string;
  createdAt?: any;
  config?: projects.ProjectConfig;
  services?: projects.ServiceState[];
  gatewayURL?: string;
  gatewayStatus?: string;
  backendEndpointURL?: string;
}

export interface ScanResult {
  name: string;
  version: string;
  scripts: Record<string, string>;
  devCommand: string;
  defaultPort: number;
  framework: string;
  hasNode: boolean;
  hasBun: boolean;
  projectPath: string;
}

export interface RunConfig {
 healthStartup?: number;
  projectPath: string;
  runtime: string;
  scriptName: string;
  port: number;
  memoryMB: number;
  cpuCores: number;
  vercelSync: boolean;
  vercelToken: string;
  vercelProject: string;
  vercelTeam: string;
  vercelEnvKey: string;
  tunnelMode: "ephemeral" | "permanent";
  cfToken: string;
  cfAccount: string;
  cfDomain: string;
  cfTunnelName: string;
}

export interface ResourceUsageEvent {
  projectID: string;
  ramMB: number;
  cpuPercent: number;
  ramAvailable?: boolean;
  cpuAvailable?: boolean;
  timestamp: number;
}

export interface TunnelStatusEvent {
  projectID: string;
  status: string;
  url: string;
  error: string;
}

export interface ProcessLogEvent {
  projectID: string;
  lines: string[];
}

export interface ProcessOOMEvent {
  projectID: string;
  memoryLimit: number;
}

export interface ServerHealthEvent {
  projectID: string;
  alive: boolean;
}
