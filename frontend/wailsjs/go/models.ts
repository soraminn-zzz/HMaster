export namespace macro {
	
	export class ActiveEntry {
	    key: string;
	    waitingTarget: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ActiveEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.key = source["key"];
	        this.waitingTarget = source["waitingTarget"];
	    }
	}
	export class Snapshot {
	    seq: number;
	    repeatKey?: ActiveEntry;
	    holdKey?: ActiveEntry;
	    mouseClick?: ActiveEntry;
	    targetApp?: string;
	    stopKey: string;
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
	        this.repeatKey = this.convertValues(source["repeatKey"], ActiveEntry);
	        this.holdKey = this.convertValues(source["holdKey"], ActiveEntry);
	        this.mouseClick = this.convertValues(source["mouseClick"], ActiveEntry);
	        this.targetApp = source["targetApp"];
	        this.stopKey = source["stopKey"];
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
