export namespace model {
	
	export class RawInfo {
	    enabled: boolean;
	    endpoint: string;
	    token: string;
	    mode: string;
	
	    static createFrom(source: any = {}) {
	        return new RawInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.enabled = source["enabled"];
	        this.endpoint = source["endpoint"];
	        this.token = source["token"];
	        this.mode = source["mode"];
	    }
	}
	export class ExtPanelConfig {
	    order?: string[];
	    enabled?: Record<string, boolean>;
	
	    static createFrom(source: any = {}) {
	        return new ExtPanelConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.order = source["order"];
	        this.enabled = source["enabled"];
	    }
	}
	export class Settings {
	    theme: string;
	    aiMode: string;
	    offline: boolean;
	    rawAddr: string;
	    rawEnabled: boolean;
	    terminalFontSize: number;
	    extPanel: ExtPanelConfig;
	
	    static createFrom(source: any = {}) {
	        return new Settings(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.theme = source["theme"];
	        this.aiMode = source["aiMode"];
	        this.offline = source["offline"];
	        this.rawAddr = source["rawAddr"];
	        this.rawEnabled = source["rawEnabled"];
	        this.terminalFontSize = source["terminalFontSize"];
	        this.extPanel = this.convertValues(source["extPanel"], ExtPanelConfig);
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
	export class Bootstrap {
	    version: string;
	    dataDir: string;
	    mode: string;
	    settings: Settings;
	    raw: RawInfo;
	
	    static createFrom(source: any = {}) {
	        return new Bootstrap(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	        this.dataDir = source["dataDir"];
	        this.mode = source["mode"];
	        this.settings = this.convertValues(source["settings"], Settings);
	        this.raw = this.convertValues(source["raw"], RawInfo);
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
	export class DetectAttempt {
	    stage: string;
	    method?: string;
	    param?: string;
	    adapter?: string;
	    ok: boolean;
	    latencyMs: number;
	    detail?: string;
	
	    static createFrom(source: any = {}) {
	        return new DetectAttempt(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.stage = source["stage"];
	        this.method = source["method"];
	        this.param = source["param"];
	        this.adapter = source["adapter"];
	        this.ok = source["ok"];
	        this.latencyMs = source["latencyMs"];
	        this.detail = source["detail"];
	    }
	}
	export class DetectRequest {
	    url: string;
	    param?: string;
	    password?: string;
	    proxy?: string;
	    adapter?: string;
	    method?: string;
	
	    static createFrom(source: any = {}) {
	        return new DetectRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.url = source["url"];
	        this.param = source["param"];
	        this.password = source["password"];
	        this.proxy = source["proxy"];
	        this.adapter = source["adapter"];
	        this.method = source["method"];
	    }
	}
	export class DetectResult {
	    ok: boolean;
	    adapter?: string;
	    method?: string;
	    param?: string;
	    latencyMs: number;
	    capabilities?: string[];
	    message?: string;
	    attempts: DetectAttempt[];
	
	    static createFrom(source: any = {}) {
	        return new DetectResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ok = source["ok"];
	        this.adapter = source["adapter"];
	        this.method = source["method"];
	        this.param = source["param"];
	        this.latencyMs = source["latencyMs"];
	        this.capabilities = source["capabilities"];
	        this.message = source["message"];
	        this.attempts = this.convertValues(source["attempts"], DetectAttempt);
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
	export class ExecResult {
	    blockId: string;
	    command: string;
	    stdout: string;
	    stderr: string;
	    exitCode: number;
	    durationMs: number;
	
	    static createFrom(source: any = {}) {
	        return new ExecResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.blockId = source["blockId"];
	        this.command = source["command"];
	        this.stdout = source["stdout"];
	        this.stderr = source["stderr"];
	        this.exitCode = source["exitCode"];
	        this.durationMs = source["durationMs"];
	    }
	}
	
	export class FileContent {
	    path: string;
	    name: string;
	    content: string;
	    base64: boolean;
	    size: number;
	    sha256: string;
	
	    static createFrom(source: any = {}) {
	        return new FileContent(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.name = source["name"];
	        this.content = source["content"];
	        this.base64 = source["base64"];
	        this.size = source["size"];
	        this.sha256 = source["sha256"];
	    }
	}
	export class FileEntry {
	    name: string;
	    path: string;
	    type: string;
	    size: number;
	    perm: string;
	    modTime: string;
	
	    static createFrom(source: any = {}) {
	        return new FileEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.path = source["path"];
	        this.type = source["type"];
	        this.size = source["size"];
	        this.perm = source["perm"];
	        this.modTime = source["modTime"];
	    }
	}
	export class GenRequest {
	    lang: string;
	    kind: string;
	    param: string;
	    password: string;
	    encode: string;
	    comments: boolean;
	    minify: boolean;
	
	    static createFrom(source: any = {}) {
	        return new GenRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.lang = source["lang"];
	        this.kind = source["kind"];
	        this.param = source["param"];
	        this.password = source["password"];
	        this.encode = source["encode"];
	        this.comments = source["comments"];
	        this.minify = source["minify"];
	    }
	}
	export class GenResult {
	    code: string;
	    filename: string;
	    lang: string;
	    kind: string;
	    size: number;
	    sha256: string;
	    warnings?: string[];
	
	    static createFrom(source: any = {}) {
	        return new GenResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.code = source["code"];
	        this.filename = source["filename"];
	        this.lang = source["lang"];
	        this.kind = source["kind"];
	        this.size = source["size"];
	        this.sha256 = source["sha256"];
	        this.warnings = source["warnings"];
	    }
	}
	export class Intent {
	    hypothesis?: string;
	    expected?: string;
	    criteria?: string;
	    evidence?: string;
	
	    static createFrom(source: any = {}) {
	        return new Intent(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.hypothesis = source["hypothesis"];
	        this.expected = source["expected"];
	        this.criteria = source["criteria"];
	        this.evidence = source["evidence"];
	    }
	}
	export class PluginInfo {
	    id: string;
	    name: string;
	    version: string;
	    description: string;
	    runtime: string;
	    enabled: boolean;
	    status: string;
	    path: string;
	    builtin: boolean;
	    actions: string[];
	    capabilities?: string[];
	
	    static createFrom(source: any = {}) {
	        return new PluginInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.version = source["version"];
	        this.description = source["description"];
	        this.runtime = source["runtime"];
	        this.enabled = source["enabled"];
	        this.status = source["status"];
	        this.path = source["path"];
	        this.builtin = source["builtin"];
	        this.actions = source["actions"];
	        this.capabilities = source["capabilities"];
	    }
	}
	export class PluginResult {
	    ok: boolean;
	    output?: string;
	    data?: Record<string, any>;
	    error?: string;
	
	    static createFrom(source: any = {}) {
	        return new PluginResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ok = source["ok"];
	        this.output = source["output"];
	        this.data = source["data"];
	        this.error = source["error"];
	    }
	}
	
	export class ServiceConn {
	    id: string;
	    name: string;
	    type: string;
	    host: string;
	    port: number;
	    auth: string;
	    username?: string;
	    password?: string;
	    key?: string;
	    database?: string;
	    tunnelId?: string;
	    state: string;
	    createdAt: number;
	    updatedAt: number;
	    extra?: Record<string, string>;
	
	    static createFrom(source: any = {}) {
	        return new ServiceConn(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.type = source["type"];
	        this.host = source["host"];
	        this.port = source["port"];
	        this.auth = source["auth"];
	        this.username = source["username"];
	        this.password = source["password"];
	        this.key = source["key"];
	        this.database = source["database"];
	        this.tunnelId = source["tunnelId"];
	        this.state = source["state"];
	        this.createdAt = source["createdAt"];
	        this.updatedAt = source["updatedAt"];
	        this.extra = source["extra"];
	    }
	}
	export class ServiceResult {
	    ok: boolean;
	    data?: Record<string, any>;
	    message?: string;
	    durationMs: number;
	
	    static createFrom(source: any = {}) {
	        return new ServiceResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ok = source["ok"];
	        this.data = source["data"];
	        this.message = source["message"];
	        this.durationMs = source["durationMs"];
	    }
	}
	export class Session {
	    id: string;
	    name: string;
	    url: string;
	    lang: string;
	    kind: string;
	    payload: string;
	    param: string;
	    password: string;
	    encode: string;
	    headers?: Record<string, string>;
	    proxy?: string;
	    group?: string;
	    note?: string;
	    state: string;
	    capabilities: string[];
	    createdAt: number;
	    updatedAt: number;
	    extra?: Record<string, string>;
	
	    static createFrom(source: any = {}) {
	        return new Session(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.url = source["url"];
	        this.lang = source["lang"];
	        this.kind = source["kind"];
	        this.payload = source["payload"];
	        this.param = source["param"];
	        this.password = source["password"];
	        this.encode = source["encode"];
	        this.headers = source["headers"];
	        this.proxy = source["proxy"];
	        this.group = source["group"];
	        this.note = source["note"];
	        this.state = source["state"];
	        this.capabilities = source["capabilities"];
	        this.createdAt = source["createdAt"];
	        this.updatedAt = source["updatedAt"];
	        this.extra = source["extra"];
	    }
	}
	export class SessionPatch {
	    name?: string;
	    group?: string;
	    note?: string;
	
	    static createFrom(source: any = {}) {
	        return new SessionPatch(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.group = source["group"];
	        this.note = source["note"];
	    }
	}
	
	export class StabilizeRequest {
	    sessionId: string;
	    mode: string;
	    host?: string;
	    port: number;
	    connectHost?: string;
	    publicUrl?: string;
	    filename?: string;
	    targetDir?: string;
	    timeoutSec?: number;
	    cols?: number;
	    rows?: number;
	
	    static createFrom(source: any = {}) {
	        return new StabilizeRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.sessionId = source["sessionId"];
	        this.mode = source["mode"];
	        this.host = source["host"];
	        this.port = source["port"];
	        this.connectHost = source["connectHost"];
	        this.publicUrl = source["publicUrl"];
	        this.filename = source["filename"];
	        this.targetDir = source["targetDir"];
	        this.timeoutSec = source["timeoutSec"];
	        this.cols = source["cols"];
	        this.rows = source["rows"];
	    }
	}
	export class UpgradeStep {
	    stage: string;
	    title: string;
	    detail: string;
	    ok: boolean;
	    latencyMs?: number;
	
	    static createFrom(source: any = {}) {
	        return new UpgradeStep(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.stage = source["stage"];
	        this.title = source["title"];
	        this.detail = source["detail"];
	        this.ok = source["ok"];
	        this.latencyMs = source["latencyMs"];
	    }
	}
	export class StabilizeResult {
	    ok: boolean;
	    mode: string;
	    session: Session;
	    source: Session;
	    tunnelId?: string;
	    scriptPath?: string;
	    message?: string;
	    steps: UpgradeStep[];
	
	    static createFrom(source: any = {}) {
	        return new StabilizeResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ok = source["ok"];
	        this.mode = source["mode"];
	        this.session = this.convertValues(source["session"], Session);
	        this.source = this.convertValues(source["source"], Session);
	        this.tunnelId = source["tunnelId"];
	        this.scriptPath = source["scriptPath"];
	        this.message = source["message"];
	        this.steps = this.convertValues(source["steps"], UpgradeStep);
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
	export class TTYDetectResult {
	    ok: boolean;
	    state: string;
	    platform: string;
	    term?: string;
	    size?: string;
	    tools?: string[];
	    canFix: boolean;
	    recommended?: string;
	    message?: string;
	
	    static createFrom(source: any = {}) {
	        return new TTYDetectResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ok = source["ok"];
	        this.state = source["state"];
	        this.platform = source["platform"];
	        this.term = source["term"];
	        this.size = source["size"];
	        this.tools = source["tools"];
	        this.canFix = source["canFix"];
	        this.recommended = source["recommended"];
	        this.message = source["message"];
	    }
	}
	export class TTYFixResult {
	    ok: boolean;
	    state: string;
	    technique: string;
	    detail?: string;
	    message?: string;
	
	    static createFrom(source: any = {}) {
	        return new TTYFixResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ok = source["ok"];
	        this.state = source["state"];
	        this.technique = source["technique"];
	        this.detail = source["detail"];
	        this.message = source["message"];
	    }
	}
	export class TestResult {
	    ok: boolean;
	    latencyMs: number;
	    capabilities?: string[];
	    message?: string;
	
	    static createFrom(source: any = {}) {
	        return new TestResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ok = source["ok"];
	        this.latencyMs = source["latencyMs"];
	        this.capabilities = source["capabilities"];
	        this.message = source["message"];
	    }
	}
	export class TimelineEvent {
	    id: string;
	    ts: number;
	    actor: string;
	    action: string;
	    session?: string;
	    summary: string;
	    ok: boolean;
	    intent?: Intent;
	    hash?: string;
	
	    static createFrom(source: any = {}) {
	        return new TimelineEvent(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.ts = source["ts"];
	        this.actor = source["actor"];
	        this.action = source["action"];
	        this.session = source["session"];
	        this.summary = source["summary"];
	        this.ok = source["ok"];
	        this.intent = this.convertValues(source["intent"], Intent);
	        this.hash = source["hash"];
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
	export class Tunnel {
	    id: string;
	    name: string;
	    kind: string;
	    sessionId: string;
	    listenAddr: string;
	    targetAddr: string;
	    upstream?: string;
	    state: string;
	    connections: number;
	    error?: string;
	    createdAt: number;
	    extra?: Record<string, string>;
	
	    static createFrom(source: any = {}) {
	        return new Tunnel(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.kind = source["kind"];
	        this.sessionId = source["sessionId"];
	        this.listenAddr = source["listenAddr"];
	        this.targetAddr = source["targetAddr"];
	        this.upstream = source["upstream"];
	        this.state = source["state"];
	        this.connections = source["connections"];
	        this.error = source["error"];
	        this.createdAt = source["createdAt"];
	        this.extra = source["extra"];
	    }
	}
	export class TunnelRequest {
	    name: string;
	    kind: string;
	    sessionId: string;
	    listenAddr: string;
	    targetAddr: string;
	    upstream?: string;
	
	    static createFrom(source: any = {}) {
	        return new TunnelRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.kind = source["kind"];
	        this.sessionId = source["sessionId"];
	        this.listenAddr = source["listenAddr"];
	        this.targetAddr = source["targetAddr"];
	        this.upstream = source["upstream"];
	    }
	}
	export class UpdateStatus {
	    current: string;
	    latest: string;
	    hasUpdate: boolean;
	    published: string;
	    channel: string;
	    patchAsset: string;
	    downloadSize: number;
	    fullSize: number;
	    updateMode: string;
	    canAutoUpdate: boolean;
	    note: string;
	
	    static createFrom(source: any = {}) {
	        return new UpdateStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.current = source["current"];
	        this.latest = source["latest"];
	        this.hasUpdate = source["hasUpdate"];
	        this.published = source["published"];
	        this.channel = source["channel"];
	        this.patchAsset = source["patchAsset"];
	        this.downloadSize = source["downloadSize"];
	        this.fullSize = source["fullSize"];
	        this.updateMode = source["updateMode"];
	        this.canAutoUpdate = source["canAutoUpdate"];
	        this.note = source["note"];
	    }
	}
	export class UpgradeResult {
	    ok: boolean;
	    session: Session;
	    fileName?: string;
	    url?: string;
	    message?: string;
	    steps: UpgradeStep[];
	
	    static createFrom(source: any = {}) {
	        return new UpgradeResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ok = source["ok"];
	        this.session = this.convertValues(source["session"], Session);
	        this.fileName = source["fileName"];
	        this.url = source["url"];
	        this.message = source["message"];
	        this.steps = this.convertValues(source["steps"], UpgradeStep);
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
	export class UpgradeSessionRequest {
	    sessionId: string;
	    target: string;
	    password?: string;
	    filename?: string;
	    targetDir?: string;
	    targetUrl?: string;
	
	    static createFrom(source: any = {}) {
	        return new UpgradeSessionRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.sessionId = source["sessionId"];
	        this.target = source["target"];
	        this.password = source["password"];
	        this.filename = source["filename"];
	        this.targetDir = source["targetDir"];
	        this.targetUrl = source["targetUrl"];
	    }
	}

}

