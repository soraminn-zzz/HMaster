export namespace macro {
	
	export class ActiveEntry {
	    kind: string;
	    key: string;
	    mode: string;
	    intervalMs?: number;
	    waitingTarget: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ActiveEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.kind = source["kind"];
	        this.key = source["key"];
	        this.mode = source["mode"];
	        this.intervalMs = source["intervalMs"];
	        this.waitingTarget = source["waitingTarget"];
	    }
	}
	export class Preferences {
	    keyIntervalMs: number;
	    mouseIntervalMs: number;
	    keyboardMode: string;
	    mouseMode: string;
	
	    static createFrom(source: any = {}) {
	        return new Preferences(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.keyIntervalMs = source["keyIntervalMs"];
	        this.mouseIntervalMs = source["mouseIntervalMs"];
	        this.keyboardMode = source["keyboardMode"];
	        this.mouseMode = source["mouseMode"];
	    }
	}
	export class SessionItem {
	    kind: string;
	    key: string;
	    mode: string;
	    intervalMs?: number;
	
	    static createFrom(source: any = {}) {
	        return new SessionItem(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.kind = source["kind"];
	        this.key = source["key"];
	        this.mode = source["mode"];
	        this.intervalMs = source["intervalMs"];
	    }
	}
	export class Snapshot {
	    seq: number;
	    active: ActiveEntry[];
	    lastSession: SessionItem[];
	    targetApp?: string;
	    stopKey: string;
	    startHotkey: string;
	    focusGuard: boolean;
	    uipiWarning?: string;
	    warningSeq: number;
	    notice?: string;
	    noticeKind?: string;
	    noticeSeq: number;
	    lastError?: string;
	    errorSeq: number;
	    pendingRelease: number;
	
	    static createFrom(source: any = {}) {
	        return new Snapshot(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.seq = source["seq"];
	        this.active = this.convertValues(source["active"], ActiveEntry);
	        this.lastSession = this.convertValues(source["lastSession"], SessionItem);
	        this.targetApp = source["targetApp"];
	        this.stopKey = source["stopKey"];
	        this.startHotkey = source["startHotkey"];
	        this.focusGuard = source["focusGuard"];
	        this.uipiWarning = source["uipiWarning"];
	        this.warningSeq = source["warningSeq"];
	        this.notice = source["notice"];
	        this.noticeKind = source["noticeKind"];
	        this.noticeSeq = source["noticeSeq"];
	        this.lastError = source["lastError"];
	        this.errorSeq = source["errorSeq"];
	        this.pendingRelease = source["pendingRelease"];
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
