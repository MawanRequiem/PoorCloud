export namespace core {
	
	export class Activity {
	    projectID: string;
	    serviceID?: string;
	    operationID?: string;
	    kind: string;
	    status: string;
	    timestamp: number;
	
	    static createFrom(source: any = {}) {
	        return new Activity(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.projectID = source["projectID"];
	        this.serviceID = source["serviceID"];
	        this.operationID = source["operationID"];
	        this.kind = source["kind"];
	        this.status = source["status"];
	        this.timestamp = source["timestamp"];
	    }
	}
	export class LogRetention {
	    days: number;
	    projectMB: number;
	    totalMB: number;
	
	    static createFrom(source: any = {}) {
	        return new LogRetention(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.days = source["days"];
	        this.projectMB = source["projectMB"];
	        this.totalMB = source["totalMB"];
	    }
	}
	export class RecoveryProject {
	    projectID: string;
	    priority: string;
	
	    static createFrom(source: any = {}) {
	        return new RecoveryProject(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.projectID = source["projectID"];
	        this.priority = source["priority"];
	    }
	}
	export class RecoveryConfig {
	    delaySeconds: number;
	    retryLimit?: number;
	    startMinimized?: boolean;
	    projects: RecoveryProject[];
	
	    static createFrom(source: any = {}) {
	        return new RecoveryConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.delaySeconds = source["delaySeconds"];
	        this.retryLimit = source["retryLimit"];
	        this.startMinimized = source["startMinimized"];
	        this.projects = this.convertValues(source["projects"], RecoveryProject);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class HostProtection {
	    mode: string;
	    cpuHeadroom: number;
	    memoryHeadroomMB: number;
	    cpuWarningPercent: number;
	    memoryWarningPercent: number;
	
	    static createFrom(source: any = {}) {
	        return new HostProtection(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.mode = source["mode"];
	        this.cpuHeadroom = source["cpuHeadroom"];
	        this.memoryHeadroomMB = source["memoryHeadroomMB"];
	        this.cpuWarningPercent = source["cpuWarningPercent"];
	        this.memoryWarningPercent = source["memoryWarningPercent"];
	    }
	}
	export class ProviderConnection {
	    connectionID: string;
	    provider: string;
	    displayName: string;
	    storageMode: string;
	    createdAt: number;
	    lastValidAt: number;
	
	    static createFrom(source: any = {}) {
	        return new ProviderConnection(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.connectionID = source["connectionID"];
	        this.provider = source["provider"];
	        this.displayName = source["displayName"];
	        this.storageMode = source["storageMode"];
	        this.createdAt = source["createdAt"];
	        this.lastValidAt = source["lastValidAt"];
	    }
	}
	export class WindowBounds {
	    x: number;
	    y: number;
	    width: number;
	    height: number;
	
	    static createFrom(source: any = {}) {
	        return new WindowBounds(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.x = source["x"];
	        this.y = source["y"];
	        this.width = source["width"];
	        this.height = source["height"];
	    }
	}
	export class RunConfigSave {
	    scriptName: string;
	    port: number;
	    memoryMB: number;
	    cpuCores: number;
	    vercelSync: boolean;
	    vercelEnvKey: string;
	    tunnelMode: string;
	    cloudflaredPath?: string;
	
	    static createFrom(source: any = {}) {
	        return new RunConfigSave(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.scriptName = source["scriptName"];
	        this.port = source["port"];
	        this.memoryMB = source["memoryMB"];
	        this.cpuCores = source["cpuCores"];
	        this.vercelSync = source["vercelSync"];
	        this.vercelEnvKey = source["vercelEnvKey"];
	        this.tunnelMode = source["tunnelMode"];
	        this.cloudflaredPath = source["cloudflaredPath"];
	    }
	}
	export class AppConfig {
	    schemaVersion?: number;
	    revision?: number;
	    lastProjectPath: string;
	    lastRunConfig?: RunConfigSave;
	    defaultRunConfig?: RunConfigSave;
	    cloudflaredPath?: string;
	    windowBounds?: WindowBounds;
	    connections?: ProviderConnection[];
	    hostProtection?: HostProtection;
	    recovery?: RecoveryConfig;
	    logRetention?: LogRetention;
	    environment?: Record<string, string>;
	
	    static createFrom(source: any = {}) {
	        return new AppConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.schemaVersion = source["schemaVersion"];
	        this.revision = source["revision"];
	        this.lastProjectPath = source["lastProjectPath"];
	        this.lastRunConfig = this.convertValues(source["lastRunConfig"], RunConfigSave);
	        this.defaultRunConfig = this.convertValues(source["defaultRunConfig"], RunConfigSave);
	        this.cloudflaredPath = source["cloudflaredPath"];
	        this.windowBounds = this.convertValues(source["windowBounds"], WindowBounds);
	        this.connections = this.convertValues(source["connections"], ProviderConnection);
	        this.hostProtection = this.convertValues(source["hostProtection"], HostProtection);
	        this.recovery = this.convertValues(source["recovery"], RecoveryConfig);
	        this.logRetention = this.convertValues(source["logRetention"], LogRetention);
	        this.environment = source["environment"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class MetricRollup {
	    mean: number;
	    peak: number;
	    coverageMS: number;
	
	    static createFrom(source: any = {}) {
	        return new MetricRollup(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.mean = source["mean"];
	        this.peak = source["peak"];
	        this.coverageMS = source["coverageMS"];
	    }
	}
	export class HostDayRollup {
	    dayStartMS: number;
	    cpu: MetricRollup;
	    memoryAvailable: MetricRollup;
	
	    static createFrom(source: any = {}) {
	        return new HostDayRollup(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.dayStartMS = source["dayStartMS"];
	        this.cpu = this.convertValues(source["cpu"], MetricRollup);
	        this.memoryAvailable = this.convertValues(source["memoryAvailable"], MetricRollup);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class HostSample {
	    timestamp: number;
	    cpuPercent?: number;
	    memoryAvailableMB?: number;
	    cpuStatus: string;
	    memoryStatus: string;
	
	    static createFrom(source: any = {}) {
	        return new HostSample(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.timestamp = source["timestamp"];
	        this.cpuPercent = source["cpuPercent"];
	        this.memoryAvailableMB = source["memoryAvailableMB"];
	        this.cpuStatus = source["cpuStatus"];
	        this.memoryStatus = source["memoryStatus"];
	    }
	}
	
	
	export class Notification {
	    id: string;
	    projectID: string;
	    serviceID?: string;
	    kind: string;
	    message: string;
	    timestamp: number;
	    count: number;
	    read: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Notification(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.projectID = source["projectID"];
	        this.serviceID = source["serviceID"];
	        this.kind = source["kind"];
	        this.message = source["message"];
	        this.timestamp = source["timestamp"];
	        this.count = source["count"];
	        this.read = source["read"];
	    }
	}
	
	
	
	export class ReleaseAsset {
	    name: string;
	    sha256: string;
	    size: number;
	
	    static createFrom(source: any = {}) {
	        return new ReleaseAsset(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.sha256 = source["sha256"];
	        this.size = source["size"];
	    }
	}
	export class ReleaseManifest {
	    version: string;
	    assets: ReleaseAsset[];
	
	    static createFrom(source: any = {}) {
	        return new ReleaseManifest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	        this.assets = this.convertValues(source["assets"], ReleaseAsset);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class ServiceDayRollup {
	    dayStartMS: number;
	    cpu: MetricRollup;
	    memory: MetricRollup;
	
	    static createFrom(source: any = {}) {
	        return new ServiceDayRollup(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.dayStartMS = source["dayStartMS"];
	        this.cpu = this.convertValues(source["cpu"], MetricRollup);
	        this.memory = this.convertValues(source["memory"], MetricRollup);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ServiceHistoryBucket {
	    startMS: number;
	    cpu: MetricRollup;
	    memory: MetricRollup;

	    static createFrom(source: any = {}) {
	        return new ServiceHistoryBucket(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.startMS = source["startMS"];
	        this.cpu = this.convertValues(source["cpu"], MetricRollup);
	        this.memory = this.convertValues(source["memory"], MetricRollup);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ServiceHistory {
	    fiveMinutes: ServiceHistoryBucket[];
	    oneHour: ServiceHistoryBucket[];
	    twentyFourHours: ServiceHistoryBucket[];
	    sevenDays: ServiceHistoryBucket[];

	    static createFrom(source: any = {}) {
	        return new ServiceHistory(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.fiveMinutes = this.convertValues(source["fiveMinutes"], ServiceHistoryBucket);
	        this.oneHour = this.convertValues(source["oneHour"], ServiceHistoryBucket);
	        this.twentyFourHours = this.convertValues(source["twentyFourHours"], ServiceHistoryBucket);
	        this.sevenDays = this.convertValues(source["sevenDays"], ServiceHistoryBucket);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

	export class SystemInfo {
	    totalRamMB: number;
	    cpuCores: number;
	    os: string;
	    arch: string;
	    appVersion: string;
	
	    static createFrom(source: any = {}) {
	        return new SystemInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.totalRamMB = source["totalRamMB"];
	        this.cpuCores = source["cpuCores"];
	        this.os = source["os"];
	        this.arch = source["arch"];
	        this.appVersion = source["appVersion"];
	    }
	}
	export class UpdateState {
	    installed: string;
	    manifest?: ReleaseManifest;
	    packageManaged: boolean;
	
	    static createFrom(source: any = {}) {
	        return new UpdateState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.installed = source["installed"];
	        this.manifest = this.convertValues(source["manifest"], ReleaseManifest);
	        this.packageManaged = source["packageManaged"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace main {
	
	export class DisconnectReport {
	    connectionID: string;
	    affectedProjects: string[];
	
	    static createFrom(source: any = {}) {
	        return new DisconnectReport(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.connectionID = source["connectionID"];
	        this.affectedProjects = source["affectedProjects"];
	    }
	}
	export class DockerInfrastructure {
	    objects: projects.DockerObject[];
	    composeAvailable: boolean;
	
	    static createFrom(source: any = {}) {
	        return new DockerInfrastructure(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.objects = this.convertValues(source["objects"], projects.DockerObject);
	        this.composeAvailable = source["composeAvailable"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace operations {
	
	export class OperationState {
	    id: string;
	    kind: string;
	    projectID?: string;
	    serviceID?: string;
	    configRevision?: number;
	    endpointSnapshot?: string;
	    endpointGeneration?: number;
	    runtimeSource?: string;
	    runtimeCatalogID?: string;
	    purpose?: string;
	    runID?: string;
	    phase: string;
	    status: string;
	    artifactID?: string;
	    deploymentID?: string;
	    errorCode?: string;
	    message?: string;
	
	    static createFrom(source: any = {}) {
	        return new OperationState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.kind = source["kind"];
	        this.projectID = source["projectID"];
	        this.serviceID = source["serviceID"];
	        this.configRevision = source["configRevision"];
	        this.endpointSnapshot = source["endpointSnapshot"];
	        this.endpointGeneration = source["endpointGeneration"];
	        this.runtimeSource = source["runtimeSource"];
	        this.runtimeCatalogID = source["runtimeCatalogID"];
	        this.purpose = source["purpose"];
	        this.runID = source["runID"];
	        this.phase = source["phase"];
	        this.status = source["status"];
	        this.artifactID = source["artifactID"];
	        this.deploymentID = source["deploymentID"];
	        this.errorCode = source["errorCode"];
	        this.message = source["message"];
	    }
	}

}

export namespace process {
	
	export class LogLineEntry {
	    seq: number;
	    runId: string;
	    serviceId?: string;
	    timestamp: number;
	    text: string;
	
	    static createFrom(source: any = {}) {
	        return new LogLineEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.seq = source["seq"];
	        this.runId = source["runId"];
	        this.serviceId = source["serviceId"];
	        this.timestamp = source["timestamp"];
	        this.text = source["text"];
	    }
	}
	export class RunConfig {
	    projectPath: string;
	    runtime: string;
	    scriptName: string;
	    port: number;
	    memoryMB: number;
	    cpuCores: number;
	    framework?: string;
	
	    static createFrom(source: any = {}) {
	        return new RunConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.projectPath = source["projectPath"];
	        this.runtime = source["runtime"];
	        this.scriptName = source["scriptName"];
	        this.port = source["port"];
	        this.memoryMB = source["memoryMB"];
	        this.cpuCores = source["cpuCores"];
	        this.framework = source["framework"];
	    }
	}

}

export namespace projects {
	
	export class EndpointBinding {
	    consumer: string;
	    envKey: string;
	
	    static createFrom(source: any = {}) {
	        return new EndpointBinding(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.consumer = source["consumer"];
	        this.envKey = source["envKey"];
	    }
	}
	export class BackendEndpointConfig {
	    mode: string;
	    endpointURL?: string;
	    tunnelMode?: string;
	    gatewayMode?: string;
	    apiPrefix?: string;
	    basePath?: string;
	    endpointEnvKey?: string;
	    stripPrefix?: boolean;
	    allowedOrigins?: string[];
	    bindings?: EndpointBinding[];
	    requiresSSE?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new BackendEndpointConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.mode = source["mode"];
	        this.endpointURL = source["endpointURL"];
	        this.tunnelMode = source["tunnelMode"];
	        this.gatewayMode = source["gatewayMode"];
	        this.apiPrefix = source["apiPrefix"];
	        this.basePath = source["basePath"];
	        this.endpointEnvKey = source["endpointEnvKey"];
	        this.stripPrefix = source["stripPrefix"];
	        this.allowedOrigins = source["allowedOrigins"];
	        this.bindings = this.convertValues(source["bindings"], EndpointBinding);
	        this.requiresSSE = source["requiresSSE"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class DeploymentOriginRecord {
	    operationID: string;
	    configRevision: number;
	    publicationGeneration: number;
	    endpointGeneration: number;
	    projectID: string;
	    teamID?: string;
	    deploymentID: string;
	    origin: string;
	    originRegistrationApproved: boolean;
	
	    static createFrom(source: any = {}) {
	        return new DeploymentOriginRecord(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.operationID = source["operationID"];
	        this.configRevision = source["configRevision"];
	        this.publicationGeneration = source["publicationGeneration"];
	        this.endpointGeneration = source["endpointGeneration"];
	        this.projectID = source["projectID"];
	        this.teamID = source["teamID"];
	        this.deploymentID = source["deploymentID"];
	        this.origin = source["origin"];
	        this.originRegistrationApproved = source["originRegistrationApproved"];
	    }
	}
	export class FrontendDeployment {
	    operationID: string;
	    configRevision: number;
	    phase?: string;
	    target?: string;
	    teamID?: string;
	    projectID?: string;
	    sourceIdentity?: string;
	    endpointSnapshot?: string;
	    endpointGeneration?: number;
	    publicationGeneration?: number;
	    originRegistrationApproved: boolean;
	    deploymentOrigin?: string;
	    previousSuccessfulOrigin?: DeploymentOriginRecord;
	    artifactID?: string;
	    deploymentID: string;
	    url: string;
	    status: string;
	    error?: string;
	    createdAt?: string;
	    priorUnresolvedOpId?: string;
	
	    static createFrom(source: any = {}) {
	        return new FrontendDeployment(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.operationID = source["operationID"];
	        this.configRevision = source["configRevision"];
	        this.phase = source["phase"];
	        this.target = source["target"];
	        this.teamID = source["teamID"];
	        this.projectID = source["projectID"];
	        this.sourceIdentity = source["sourceIdentity"];
	        this.endpointSnapshot = source["endpointSnapshot"];
	        this.endpointGeneration = source["endpointGeneration"];
	        this.publicationGeneration = source["publicationGeneration"];
	        this.originRegistrationApproved = source["originRegistrationApproved"];
	        this.deploymentOrigin = source["deploymentOrigin"];
	        this.previousSuccessfulOrigin = this.convertValues(source["previousSuccessfulOrigin"], DeploymentOriginRecord);
	        this.artifactID = source["artifactID"];
	        this.deploymentID = source["deploymentID"];
	        this.url = source["url"];
	        this.status = source["status"];
	        this.error = source["error"];
	        this.createdAt = source["createdAt"];
	        this.priorUnresolvedOpId = source["priorUnresolvedOpId"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class DeploymentTombstone {
	    projectID: string;
	    deployment: FrontendDeployment;
	    // Go type: time
	    createdAt: any;
	
	    static createFrom(source: any = {}) {
	        return new DeploymentTombstone(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.projectID = source["projectID"];
	        this.deployment = this.convertValues(source["deployment"], FrontendDeployment);
	        this.createdAt = this.convertValues(source["createdAt"], null);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class DockerActionReview {
	    id: string;
	    kind: string;
	    image?: string;
	    registry?: string;
	    context?: string;
	    dockerfile?: string;
	    dockerfileSHA256?: string;
	    daemon: string;
	    previousImage?: string;
	    name?: string;
	
	    static createFrom(source: any = {}) {
	        return new DockerActionReview(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.kind = source["kind"];
	        this.image = source["image"];
	        this.registry = source["registry"];
	        this.context = source["context"];
	        this.dockerfile = source["dockerfile"];
	        this.dockerfileSHA256 = source["dockerfileSHA256"];
	        this.daemon = source["daemon"];
	        this.previousImage = source["previousImage"];
	        this.name = source["name"];
	    }
	}
	export class DockerBindMount {
	    source: string;
	    target: string;
	    readOnly: boolean;
	
	    static createFrom(source: any = {}) {
	        return new DockerBindMount(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.source = source["source"];
	        this.target = source["target"];
	        this.readOnly = source["readOnly"];
	    }
	}
	export class DockerContainerMount {
	    type: string;
	    source: string;
	    destination: string;
	    readOnly: boolean;

	    static createFrom(source: any = {}) {
	        return new DockerContainerMount(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.type = source["type"];
	        this.source = source["source"];
	        this.destination = source["destination"];
	        this.readOnly = source["readOnly"];
	    }
	}
	export class DockerContainerPort {
	    containerPort: string;
	    hostIP: string;
	    hostPort: string;

	    static createFrom(source: any = {}) {
	        return new DockerContainerPort(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.containerPort = source["containerPort"];
	        this.hostIP = source["hostIP"];
	        this.hostPort = source["hostPort"];
	    }
	}
	export class DockerContainerDetails {
	    logs: string;
	    logsTruncated: boolean;
	    logsUnavailable: boolean;
	    statsAvailable: boolean;
	    cpuPercent: number;
	    memoryUsageBytes: number;
	    memoryLimitBytes: number;
	    configuredMemoryBytes: number;
	    configuredNanoCPUs: number;
	    configuredCPUQuota: number;
	    configuredCPUPeriod: number;
	    ports: DockerContainerPort[];
	    mounts: DockerContainerMount[];

	    static createFrom(source: any = {}) {
	        return new DockerContainerDetails(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.logs = source["logs"];
	        this.logsTruncated = source["logsTruncated"];
	        this.logsUnavailable = source["logsUnavailable"];
	        this.statsAvailable = source["statsAvailable"];
	        this.cpuPercent = source["cpuPercent"];
	        this.memoryUsageBytes = source["memoryUsageBytes"];
	        this.memoryLimitBytes = source["memoryLimitBytes"];
	        this.configuredMemoryBytes = source["configuredMemoryBytes"];
	        this.configuredNanoCPUs = source["configuredNanoCPUs"];
	        this.configuredCPUQuota = source["configuredCPUQuota"];
	        this.configuredCPUPeriod = source["configuredCPUPeriod"];
	        this.ports = this.convertValues(source["ports"], DockerContainerPort);
	        this.mounts = this.convertValues(source["mounts"], DockerContainerMount);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}


	export class DockerLink {
	    daemon: string;
	    containerID: string;
	    name: string;
	    startWithProject?: boolean;

	    static createFrom(source: any = {}) {
	        return new DockerLink(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.daemon = source["daemon"];
	        this.containerID = source["containerID"];
	        this.name = source["name"];
	        this.startWithProject = source["startWithProject"];
	    }
	}
	export class DockerObject {
	    id: string;
	    name: string;
	    kind: string;
	    status: string;
	    image?: string;
	    daemon: string;
	    linkedProjects: number;
	    linkedProjectIDs?: string[];
	    memberIDs?: string[];
	    owned: boolean;
	
	    static createFrom(source: any = {}) {
	        return new DockerObject(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.kind = source["kind"];
	        this.status = source["status"];
	        this.image = source["image"];
	        this.daemon = source["daemon"];
	        this.linkedProjects = source["linkedProjects"];
	        this.linkedProjectIDs = source["linkedProjectIDs"];
	        this.memberIDs = source["memberIDs"];
	        this.owned = source["owned"];
	    }
	}
	export class DockerVolumeMount {
	    source: string;
	    target: string;
	    readOnly: boolean;
	
	    static createFrom(source: any = {}) {
	        return new DockerVolumeMount(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.source = source["source"];
	        this.target = source["target"];
	        this.readOnly = source["readOnly"];
	    }
	}
	export class DockerReview {
	    serviceID: string;
	    image: string;
	    argv: string[];
	    fingerprint: string;
	    volumes?: DockerVolumeMount[];
	    bindMounts?: DockerBindMount[];
	
	    static createFrom(source: any = {}) {
	        return new DockerReview(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.serviceID = source["serviceID"];
	        this.image = source["image"];
	        this.argv = source["argv"];
	        this.fingerprint = source["fingerprint"];
	        this.volumes = this.convertValues(source["volumes"], DockerVolumeMount);
	        this.bindMounts = this.convertValues(source["bindMounts"], DockerBindMount);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class DockerServiceConfig {
	    authorizedComposePaths: string[];
	    selectedService: string;
	    declaredContainerPort: number;
	    writableMountSubpaths?: string[];
	    reviewFingerprint?: string;
	
	    static createFrom(source: any = {}) {
	        return new DockerServiceConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.authorizedComposePaths = source["authorizedComposePaths"];
	        this.selectedService = source["selectedService"];
	        this.declaredContainerPort = source["declaredContainerPort"];
	        this.writableMountSubpaths = source["writableMountSubpaths"];
	        this.reviewFingerprint = source["reviewFingerprint"];
	    }
	}
	
	
	export class FrontendConfig {
	    connectionID: string;
	    projectID: string;
	    teamID?: string;
	    target: string;
	    branch?: string;
	    envKey: string;
	    requestMode: string;
	    bindings?: EndpointBinding[];
	    origin?: string;
	    autoSync: boolean;
	
	    static createFrom(source: any = {}) {
	        return new FrontendConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.connectionID = source["connectionID"];
	        this.projectID = source["projectID"];
	        this.teamID = source["teamID"];
	        this.target = source["target"];
	        this.branch = source["branch"];
	        this.envKey = source["envKey"];
	        this.requestMode = source["requestMode"];
	        this.bindings = this.convertValues(source["bindings"], EndpointBinding);
	        this.origin = source["origin"];
	        this.autoSync = source["autoSync"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class GitUpdate {
	    reviewID: string;
	    projectID: string;
	    serviceIDs: string[];
	    configRevision: number;
	    root: string;
	    branch: string;
	    remote: string;
	    current: string;
	    incoming: string;
	    changeSummary?: string;
	    dependencyInstalls?: string[];
	
	    static createFrom(source: any = {}) {
	        return new GitUpdate(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.reviewID = source["reviewID"];
	        this.projectID = source["projectID"];
	        this.serviceIDs = source["serviceIDs"];
	        this.configRevision = source["configRevision"];
	        this.root = source["root"];
	        this.branch = source["branch"];
	        this.remote = source["remote"];
	        this.current = source["current"];
	        this.incoming = source["incoming"];
	        this.changeSummary = source["changeSummary"];
	        this.dependencyInstalls = source["dependencyInstalls"];
	    }
	}
	export class HealthConfig {
	    path: string;
	    expectedStatus: number;
	    startupSeconds: number;
	
	    static createFrom(source: any = {}) {
	        return new HealthConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.expectedStatus = source["expectedStatus"];
	        this.startupSeconds = source["startupSeconds"];
	    }
	}
	export class LiveLimitImpact {
	    currentCPUCores: number;
	    currentMemoryMB: number;
	    cpu: string;
	    memory: string;
	
	    static createFrom(source: any = {}) {
	        return new LiveLimitImpact(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.currentCPUCores = source["currentCPUCores"];
	        this.currentMemoryMB = source["currentMemoryMB"];
	        this.cpu = source["cpu"];
	        this.memory = source["memory"];
	    }
	}
	export class LiveLimitRequest {
	    projectID: string;
	    serviceID: string;
	    applicationRunID: string;
	    serviceRunID: string;
	    configRevision: number;
	    cpuCores: number;
	    memoryMB: number;
	
	    static createFrom(source: any = {}) {
	        return new LiveLimitRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.projectID = source["projectID"];
	        this.serviceID = source["serviceID"];
	        this.applicationRunID = source["applicationRunID"];
	        this.serviceRunID = source["serviceRunID"];
	        this.configRevision = source["configRevision"];
	        this.cpuCores = source["cpuCores"];
	        this.memoryMB = source["memoryMB"];
	    }
	}
	export class ServiceBuildRecord {
	    artifactID?: string;
	    projectID: string;
	    serviceID: string;
	    buildOperationID: string;
	    configRevision: number;
	    endpointSnapshot: string;
	    endpointGeneration: number;
	    purpose: string;
	    // Go type: time
	    createdAt: any;
	
	    static createFrom(source: any = {}) {
	        return new ServiceBuildRecord(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.artifactID = source["artifactID"];
	        this.projectID = source["projectID"];
	        this.serviceID = source["serviceID"];
	        this.buildOperationID = source["buildOperationID"];
	        this.configRevision = source["configRevision"];
	        this.endpointSnapshot = source["endpointSnapshot"];
	        this.endpointGeneration = source["endpointGeneration"];
	        this.purpose = source["purpose"];
	        this.createdAt = this.convertValues(source["createdAt"], null);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class PreviewState {
	    projectID: string;
	    serviceID: string;
	    url: string;
	    runtimeMode: string;
	    artifact?: ServiceBuildRecord;
	
	    static createFrom(source: any = {}) {
	        return new PreviewState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.projectID = source["projectID"];
	        this.serviceID = source["serviceID"];
	        this.url = source["url"];
	        this.runtimeMode = source["runtimeMode"];
	        this.artifact = this.convertValues(source["artifact"], ServiceBuildRecord);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class URLAction {
	    id: string;
	    kind: string;
	    path?: string;
	    key?: string;
	    destination?: string;
	
	    static createFrom(source: any = {}) {
	        return new URLAction(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.kind = source["kind"];
	        this.path = source["path"];
	        this.key = source["key"];
	        this.destination = source["destination"];
	    }
	}
	export class VercelDeliveryConfig {
	    deliveryMode: string;
	    sourceServiceID?: string;
	    projectName?: string;
	
	    static createFrom(source: any = {}) {
	        return new VercelDeliveryConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.deliveryMode = source["deliveryMode"];
	        this.sourceServiceID = source["sourceServiceID"];
	        this.projectName = source["projectName"];
	    }
	}
	export class StructuredCommand {
	    executable: string;
	    args?: string[];
	
	    static createFrom(source: any = {}) {
	        return new StructuredCommand(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.executable = source["executable"];
	        this.args = source["args"];
	    }
	}
	export class RecipeConfig {
	    id: string;
	    devScript?: string;
	    buildScript?: string;
	    previewScript?: string;
	    pythonImportTarget?: string;
	    phpDocumentRoot?: string;
	    phpEntryPoint?: string;
	    goPackage?: string;
	
	    static createFrom(source: any = {}) {
	        return new RecipeConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.devScript = source["devScript"];
	        this.buildScript = source["buildScript"];
	        this.previewScript = source["previewScript"];
	        this.pythonImportTarget = source["pythonImportTarget"];
	        this.phpDocumentRoot = source["phpDocumentRoot"];
	        this.phpEntryPoint = source["phpEntryPoint"];
	        this.goPackage = source["goPackage"];
	    }
	}
	export class RuntimeSelectionConfig {
	    source: string;
	    catalogID?: string;
	
	    static createFrom(source: any = {}) {
	        return new RuntimeSelectionConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.source = source["source"];
	        this.catalogID = source["catalogID"];
	    }
	}
	export class ServiceConfig {
	    serviceID: string;
	    role: string;
	    rootDir: string;
	    runtimeKind: string;
	    runtime: string;
	    runtimeSelection?: RuntimeSelectionConfig;
	    recipe?: RecipeConfig;
	    devCommand?: StructuredCommand;
	    buildCommand?: StructuredCommand;
	    previewCommand?: StructuredCommand;
	    previewKind?: string;
	    port: number;
	    bindAddress?: string;
	    publicBindConfirmed?: boolean;
	    outputDir?: string;
	    health: HealthConfig;
	    cpuCores: number;
	    memoryMB: number;
	    envBindings?: Record<string, string>;
	    inheritEnvironment?: boolean;
	    secretRefs?: Record<string, string>;
	    docker?: DockerServiceConfig;
	
	    static createFrom(source: any = {}) {
	        return new ServiceConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.serviceID = source["serviceID"];
	        this.role = source["role"];
	        this.rootDir = source["rootDir"];
	        this.runtimeKind = source["runtimeKind"];
	        this.runtime = source["runtime"];
	        this.runtimeSelection = this.convertValues(source["runtimeSelection"], RuntimeSelectionConfig);
	        this.recipe = this.convertValues(source["recipe"], RecipeConfig);
	        this.devCommand = this.convertValues(source["devCommand"], StructuredCommand);
	        this.buildCommand = this.convertValues(source["buildCommand"], StructuredCommand);
	        this.previewCommand = this.convertValues(source["previewCommand"], StructuredCommand);
	        this.previewKind = source["previewKind"];
	        this.port = source["port"];
	        this.bindAddress = source["bindAddress"];
	        this.publicBindConfirmed = source["publicBindConfirmed"];
	        this.outputDir = source["outputDir"];
	        this.health = this.convertValues(source["health"], HealthConfig);
	        this.cpuCores = source["cpuCores"];
	        this.memoryMB = source["memoryMB"];
	        this.envBindings = source["envBindings"];
	        this.inheritEnvironment = source["inheritEnvironment"];
	        this.secretRefs = source["secretRefs"];
	        this.docker = this.convertValues(source["docker"], DockerServiceConfig);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class PublishingConfig {
	    mode: string;
	    target?: string;
	    requiresSSE?: boolean;
	    connectionID?: string;
	    accountID?: string;
	    zoneID?: string;
	    hostname?: string;
	    tunnelID?: string;
	    dnsRecordID?: string;
	    ownedTunnel: boolean;
	    ownedDNS: boolean;
	
	    static createFrom(source: any = {}) {
	        return new PublishingConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.mode = source["mode"];
	        this.target = source["target"];
	        this.requiresSSE = source["requiresSSE"];
	        this.connectionID = source["connectionID"];
	        this.accountID = source["accountID"];
	        this.zoneID = source["zoneID"];
	        this.hostname = source["hostname"];
	        this.tunnelID = source["tunnelID"];
	        this.dnsRecordID = source["dnsRecordID"];
	        this.ownedTunnel = source["ownedTunnel"];
	        this.ownedDNS = source["ownedDNS"];
	    }
	}
	export class ProjectConfig {
	    run: process.RunConfig;
	    health: HealthConfig;
	    publishing: PublishingConfig;
	    frontend?: FrontendConfig;
	    services?: ServiceConfig[];
	    backendEndpoint?: BackendEndpointConfig;
	    vercelDelivery?: VercelDeliveryConfig;
	    authorizedRoots?: string[];
	    urlActions?: URLAction[];
	    environment?: Record<string, string>;
	    dockerLinks?: DockerLink[];
	
	    static createFrom(source: any = {}) {
	        return new ProjectConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.run = this.convertValues(source["run"], process.RunConfig);
	        this.health = this.convertValues(source["health"], HealthConfig);
	        this.publishing = this.convertValues(source["publishing"], PublishingConfig);
	        this.frontend = this.convertValues(source["frontend"], FrontendConfig);
	        this.services = this.convertValues(source["services"], ServiceConfig);
	        this.backendEndpoint = this.convertValues(source["backendEndpoint"], BackendEndpointConfig);
	        this.vercelDelivery = this.convertValues(source["vercelDelivery"], VercelDeliveryConfig);
	        this.authorizedRoots = source["authorizedRoots"];
	        this.urlActions = this.convertValues(source["urlActions"], URLAction);
	        this.environment = source["environment"];
	        this.dockerLinks = this.convertValues(source["dockerLinks"], DockerLink);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ServiceState {
	    serviceID: string;
	    role: string;
	    port: number;
	    runID?: string;
	    status: string;
	    health: string;
	    runtimeMode?: string;
	    localURL?: string;
	    pid?: number;
	    artifact?: ServiceBuildRecord;
	    error?: string;
	    // Go type: time
	    startedAt?: any;
	
	    static createFrom(source: any = {}) {
	        return new ServiceState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.serviceID = source["serviceID"];
	        this.role = source["role"];
	        this.port = source["port"];
	        this.runID = source["runID"];
	        this.status = source["status"];
	        this.health = source["health"];
	        this.runtimeMode = source["runtimeMode"];
	        this.localURL = source["localURL"];
	        this.pid = source["pid"];
	        this.artifact = this.convertValues(source["artifact"], ServiceBuildRecord);
	        this.error = source["error"];
	        this.startedAt = this.convertValues(source["startedAt"], null);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class PublicBackendHealth {
	    status: string;
	    url?: string;
	    httpStatus?: number;
	    message?: string;
	
	    static createFrom(source: any = {}) {
	        return new PublicBackendHealth(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.status = source["status"];
	        this.url = source["url"];
	        this.httpStatus = source["httpStatus"];
	        this.message = source["message"];
	    }
	}
	export class ProjectState {
	    projectID: string;
	    runID?: string;
	    revision: number;
	    configRevision: number;
	    endpointGeneration: number;
	    publicationGeneration: number;
	    publicHealth: PublicBackendHealth;
	    deployment?: FrontendDeployment;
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
	    ramAvailable: boolean;
	    cpuPercent: number;
	    cpuAvailable: boolean;
	    memoryLimitMB: number;
	    cpuCores: number;
	    runtime: string;
	    scriptName: string;
	    projectPath: string;
	    devCommand: string;
	    hasNode: boolean;
	    hasBun: boolean;
	    needsAttention?: boolean;
	    attentionReason?: string;
	    // Go type: time
	    createdAt: any;
	    config: ProjectConfig;
	    services?: ServiceState[];
	    gatewayURL?: string;
	    gatewayStatus?: string;
	    backendEndpointURL?: string;
	
	    static createFrom(source: any = {}) {
	        return new ProjectState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.projectID = source["projectID"];
	        this.runID = source["runID"];
	        this.revision = source["revision"];
	        this.configRevision = source["configRevision"];
	        this.endpointGeneration = source["endpointGeneration"];
	        this.publicationGeneration = source["publicationGeneration"];
	        this.publicHealth = this.convertValues(source["publicHealth"], PublicBackendHealth);
	        this.deployment = this.convertValues(source["deployment"], FrontendDeployment);
	        this.name = source["name"];
	        this.version = source["version"];
	        this.framework = source["framework"];
	        this.port = source["port"];
	        this.tunnelURL = source["tunnelURL"];
	        this.tunnelStatus = source["tunnelStatus"];
	        this.status = source["status"];
	        this.processStatus = source["processStatus"];
	        this.healthStatus = source["healthStatus"];
	        this.publishingStatus = source["publishingStatus"];
	        this.limitsStatus = source["limitsStatus"];
	        this.frontendStatus = source["frontendStatus"];
	        this.ramMB = source["ramMB"];
	        this.ramAvailable = source["ramAvailable"];
	        this.cpuPercent = source["cpuPercent"];
	        this.cpuAvailable = source["cpuAvailable"];
	        this.memoryLimitMB = source["memoryLimitMB"];
	        this.cpuCores = source["cpuCores"];
	        this.runtime = source["runtime"];
	        this.scriptName = source["scriptName"];
	        this.projectPath = source["projectPath"];
	        this.devCommand = source["devCommand"];
	        this.hasNode = source["hasNode"];
	        this.hasBun = source["hasBun"];
	        this.needsAttention = source["needsAttention"];
	        this.attentionReason = source["attentionReason"];
	        this.createdAt = this.convertValues(source["createdAt"], null);
	        this.config = this.convertValues(source["config"], ProjectConfig);
	        this.services = this.convertValues(source["services"], ServiceState);
	        this.gatewayURL = source["gatewayURL"];
	        this.gatewayStatus = source["gatewayStatus"];
	        this.backendEndpointURL = source["backendEndpointURL"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	
	
	
	
	
	export class ServiceSecretRecord {
	    projectID: string;
	    serviceID: string;
	    envKey: string;
	    referenceID: string;
	    storageMode: string;
	
	    static createFrom(source: any = {}) {
	        return new ServiceSecretRecord(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.projectID = source["projectID"];
	        this.serviceID = source["serviceID"];
	        this.envKey = source["envKey"];
	        this.referenceID = source["referenceID"];
	        this.storageMode = source["storageMode"];
	    }
	}
	export class ServiceSecretWriteRequest {
	    projectID: string;
	    serviceID: string;
	    envKey: string;
	    value: string;
	    storageMode: string;
	
	    static createFrom(source: any = {}) {
	        return new ServiceSecretWriteRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.projectID = source["projectID"];
	        this.serviceID = source["serviceID"];
	        this.envKey = source["envKey"];
	        this.value = source["value"];
	        this.storageMode = source["storageMode"];
	    }
	}
	
	
	
	export class URLActionResult {
	    id: string;
	    status: string;
	    message?: string;
	    configRevision: number;
	    endpointGeneration: number;
	
	    static createFrom(source: any = {}) {
	        return new URLActionResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.status = source["status"];
	        this.message = source["message"];
	        this.configRevision = source["configRevision"];
	        this.endpointGeneration = source["endpointGeneration"];
	    }
	}
	export class VaultConsumer {
	    projectID: string;
	    serviceID: string;
	    envKey: string;
	
	    static createFrom(source: any = {}) {
	        return new VaultConsumer(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.projectID = source["projectID"];
	        this.serviceID = source["serviceID"];
	        this.envKey = source["envKey"];
	    }
	}
	export class VaultItem {
	    id: string;
	    name: string;
	    storageMode: string;
	    version: number;
	    consumers: VaultConsumer[];
	
	    static createFrom(source: any = {}) {
	        return new VaultItem(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.storageMode = source["storageMode"];
	        this.version = source["version"];
	        this.consumers = this.convertValues(source["consumers"], VaultConsumer);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace runtimes {
	
	export class CatalogEntry {
	    id: string;
	    product: string;
	    version: string;
	    os: string;
	    arch: string;
	    cpuRequirement?: string;
	    libcRequirement?: string;
	    url: string;
	    permittedRedirectHosts: string[];
	    format: string;
	    stripComponents: number;
	    maxCompressedBytes: number;
	    maxExtractedBytes: number;
	    maxFileCount: number;
	    expectedSHA256: string;
	    relativeExecutable: string;
	    relativePackageExec?: string;
	    probeArgv: string[];
	    expectedVersionPattern: string;
	    verifiedDate: string;
	
	    static createFrom(source: any = {}) {
	        return new CatalogEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.product = source["product"];
	        this.version = source["version"];
	        this.os = source["os"];
	        this.arch = source["arch"];
	        this.cpuRequirement = source["cpuRequirement"];
	        this.libcRequirement = source["libcRequirement"];
	        this.url = source["url"];
	        this.permittedRedirectHosts = source["permittedRedirectHosts"];
	        this.format = source["format"];
	        this.stripComponents = source["stripComponents"];
	        this.maxCompressedBytes = source["maxCompressedBytes"];
	        this.maxExtractedBytes = source["maxExtractedBytes"];
	        this.maxFileCount = source["maxFileCount"];
	        this.expectedSHA256 = source["expectedSHA256"];
	        this.relativeExecutable = source["relativeExecutable"];
	        this.relativePackageExec = source["relativePackageExec"];
	        this.probeArgv = source["probeArgv"];
	        this.expectedVersionPattern = source["expectedVersionPattern"];
	        this.verifiedDate = source["verifiedDate"];
	    }
	}
	export class RuntimeStatus {
	    catalogEntry: CatalogEntry;
	    available: boolean;
	    installed: boolean;
	    inUse: boolean;
	    diskSizeBytes: number;
	    installedPath?: string;
	    version?: string;
	
	    static createFrom(source: any = {}) {
	        return new RuntimeStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.catalogEntry = this.convertValues(source["catalogEntry"], CatalogEntry);
	        this.available = source["available"];
	        this.installed = source["installed"];
	        this.inUse = source["inUse"];
	        this.diskSizeBytes = source["diskSizeBytes"];
	        this.installedPath = source["installedPath"];
	        this.version = source["version"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class SystemCandidate {
	    product: string;
	    version: string;
	    path: string;
	    source: string;
	    probeOutput: string;
	
	    static createFrom(source: any = {}) {
	        return new SystemCandidate(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.product = source["product"];
	        this.version = source["version"];
	        this.path = source["path"];
	        this.source = source["source"];
	        this.probeOutput = source["probeOutput"];
	    }
	}

}

export namespace scanner {
	
	export class RecipeCandidate {
	    id: string;
	    devScript?: string;
	    buildScript?: string;
	    previewScript?: string;
	    pythonImportTarget?: string;
	    phpDocumentRoot?: string;
	    phpEntryPoint?: string;
	    goPackage?: string;
	
	    static createFrom(source: any = {}) {
	        return new RecipeCandidate(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.devScript = source["devScript"];
	        this.buildScript = source["buildScript"];
	        this.previewScript = source["previewScript"];
	        this.pythonImportTarget = source["pythonImportTarget"];
	        this.phpDocumentRoot = source["phpDocumentRoot"];
	        this.phpEntryPoint = source["phpEntryPoint"];
	        this.goPackage = source["goPackage"];
	    }
	}
	export class ServiceCommand {
	    executable: string;
	    args?: string[];
	
	    static createFrom(source: any = {}) {
	        return new ServiceCommand(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.executable = source["executable"];
	        this.args = source["args"];
	    }
	}
	export class ServiceCandidate {
	    serviceID: string;
	    role: string;
	    rootDir: string;
	    runtime: string;
	    framework?: string;
	    devCommand?: ServiceCommand;
	    buildCommand?: ServiceCommand;
	    previewCommand?: ServiceCommand;
	    previewKind?: string;
	    port: number;
	    outputDir?: string;
	    recipe?: RecipeCandidate;
	
	    static createFrom(source: any = {}) {
	        return new ServiceCandidate(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.serviceID = source["serviceID"];
	        this.role = source["role"];
	        this.rootDir = source["rootDir"];
	        this.runtime = source["runtime"];
	        this.framework = source["framework"];
	        this.devCommand = this.convertValues(source["devCommand"], ServiceCommand);
	        this.buildCommand = this.convertValues(source["buildCommand"], ServiceCommand);
	        this.previewCommand = this.convertValues(source["previewCommand"], ServiceCommand);
	        this.previewKind = source["previewKind"];
	        this.port = source["port"];
	        this.outputDir = source["outputDir"];
	        this.recipe = this.convertValues(source["recipe"], RecipeCandidate);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ApplicationScanResult {
	    name: string;
	    rootDir: string;
	    services: ServiceCandidate[];
	
	    static createFrom(source: any = {}) {
	        return new ApplicationScanResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.rootDir = source["rootDir"];
	        this.services = this.convertValues(source["services"], ServiceCandidate);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class ScanResult {
	    name: string;
	    version: string;
	    scripts: Record<string, string>;
	    dependencies: Record<string, string>;
	    devCommand: string;
	    defaultPort: number;
	    framework: string;
	    manifestFingerprint: string;
	    hasNode: boolean;
	    nodeVersion: string;
	    hasBun: boolean;
	    bunVersion: string;
	    projectPath: string;
	
	    static createFrom(source: any = {}) {
	        return new ScanResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.version = source["version"];
	        this.scripts = source["scripts"];
	        this.dependencies = source["dependencies"];
	        this.devCommand = source["devCommand"];
	        this.defaultPort = source["defaultPort"];
	        this.framework = source["framework"];
	        this.manifestFingerprint = source["manifestFingerprint"];
	        this.hasNode = source["hasNode"];
	        this.nodeVersion = source["nodeVersion"];
	        this.hasBun = source["hasBun"];
	        this.bunVersion = source["bunVersion"];
	        this.projectPath = source["projectPath"];
	    }
	}
	

}

export namespace vercel {
	
	export class EnvChangeSummary {
	    key: string;
	    target: string;
	    gitBranch?: string;
	    action: string;
	    customEnvironmentIds?: string[];
	
	    static createFrom(source: any = {}) {
	        return new EnvChangeSummary(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.key = source["key"];
	        this.target = source["target"];
	        this.gitBranch = source["gitBranch"];
	        this.action = source["action"];
	        this.customEnvironmentIds = source["customEnvironmentIds"];
	    }
	}
	export class DeploymentPreparation {
	    preparationID: string;
	    projectID: string;
	    projectRevision: number;
	    deliveryMode: string;
	    providerProjectId: string;
	    providerProjectName: string;
	    providerTeamId: string;
	    target: string;
	    branch?: string;
	    gitSourceSummary?: string;
	    publicEndpoint: string;
	    envChanges: EnvChangeSummary[];
	    incompatibilities?: string[];
	    willCreateProject?: boolean;
	    intendedProjectName?: string;
	    fileCount?: number;
	    totalBytes?: number;
	    artifactID?: string;
	    // Go type: time
	    expiresAt: any;
	
	    static createFrom(source: any = {}) {
	        return new DeploymentPreparation(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.preparationID = source["preparationID"];
	        this.projectID = source["projectID"];
	        this.projectRevision = source["projectRevision"];
	        this.deliveryMode = source["deliveryMode"];
	        this.providerProjectId = source["providerProjectId"];
	        this.providerProjectName = source["providerProjectName"];
	        this.providerTeamId = source["providerTeamId"];
	        this.target = source["target"];
	        this.branch = source["branch"];
	        this.gitSourceSummary = source["gitSourceSummary"];
	        this.publicEndpoint = source["publicEndpoint"];
	        this.envChanges = this.convertValues(source["envChanges"], EnvChangeSummary);
	        this.incompatibilities = source["incompatibilities"];
	        this.willCreateProject = source["willCreateProject"];
	        this.intendedProjectName = source["intendedProjectName"];
	        this.fileCount = source["fileCount"];
	        this.totalBytes = source["totalBytes"];
	        this.artifactID = source["artifactID"];
	        this.expiresAt = this.convertValues(source["expiresAt"], null);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class SyncResult {
	    envUpdated: boolean;
	    deploymentID: string;
	    deploymentURL: string;
	    status: string;
	
	    static createFrom(source: any = {}) {
	        return new SyncResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.envUpdated = source["envUpdated"];
	        this.deploymentID = source["deploymentID"];
	        this.deploymentURL = source["deploymentURL"];
	        this.status = source["status"];
	    }
	}
	export class VercelDeploymentStatus {
	    id: string;
	    url: string;
	    readyState: string;
	
	    static createFrom(source: any = {}) {
	        return new VercelDeploymentStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.url = source["url"];
	        this.readyState = source["readyState"];
	    }
	}
	export class VercelPagination {
	    count: number;
	    prev?: number;
	    next?: number;
	
	    static createFrom(source: any = {}) {
	        return new VercelPagination(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.count = source["count"];
	        this.prev = source["prev"];
	        this.next = source["next"];
	    }
	}
	export class VercelProjectLink {
	    type: string;
	    repo?: string;
	    repoId?: number[];
	    org?: string;
	    productionBranch?: string;
	    projectId?: number[];
	    projectName?: string;
	    projectNamespace?: string;
	    projectNameWithNamespace?: string;
	    projectUrl?: string;
	    name?: string;
	    slug?: string;
	    owner?: string;
	    uuid?: string;
	    workspaceUuid?: string;
	
	    static createFrom(source: any = {}) {
	        return new VercelProjectLink(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.type = source["type"];
	        this.repo = source["repo"];
	        this.repoId = source["repoId"];
	        this.org = source["org"];
	        this.productionBranch = source["productionBranch"];
	        this.projectId = source["projectId"];
	        this.projectName = source["projectName"];
	        this.projectNamespace = source["projectNamespace"];
	        this.projectNameWithNamespace = source["projectNameWithNamespace"];
	        this.projectUrl = source["projectUrl"];
	        this.name = source["name"];
	        this.slug = source["slug"];
	        this.owner = source["owner"];
	        this.uuid = source["uuid"];
	        this.workspaceUuid = source["workspaceUuid"];
	    }
	}
	export class VercelProject {
	    id: string;
	    name: string;
	    framework?: string;
	    link?: VercelProjectLink;
	    buildCommand?: string;
	    installCommand?: string;
	    outputDirectory?: string;
	    rootDirectory?: string;
	
	    static createFrom(source: any = {}) {
	        return new VercelProject(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.framework = source["framework"];
	        this.link = this.convertValues(source["link"], VercelProjectLink);
	        this.buildCommand = source["buildCommand"];
	        this.installCommand = source["installCommand"];
	        this.outputDirectory = source["outputDirectory"];
	        this.rootDirectory = source["rootDirectory"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class VercelProjectsResponse {
	    projects: VercelProject[];
	    pagination: VercelPagination;
	
	    static createFrom(source: any = {}) {
	        return new VercelProjectsResponse(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.projects = this.convertValues(source["projects"], VercelProject);
	        this.pagination = this.convertValues(source["pagination"], VercelPagination);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

