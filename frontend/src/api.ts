import type { Capabilities, JobDTO, Session, State } from './contracts';
import { LibraryClient,parseUploadDTO,type UploadDTO,parseArchiveDTO,type ArchiveDTO,parseTagMutationDTO,type TagMutationCommand } from './contracts';
import { createSubscriber } from 'svelte/reactivity';
import { prototypeInfo, type PrototypeInfo } from './grid';

export class APIError extends Error {
  readonly status: number;
  readonly host: string;
  readonly code: string;
  readonly requestID: string;
  readonly progress: unknown;
  constructor(message: string, status: number, host: string, code = '', requestID = '', progress?: unknown) {
    super(message);
    this.status = status;
    this.host = host;
    this.code = code;
    this.requestID = requestID;
    this.progress = progress;
  }
}

function record(value: unknown): Record<string, unknown> {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) {
    throw new Error('Invalid API response');
  }
  return value as Record<string, unknown>;
}

function text(value: unknown): string {
  if (typeof value !== 'string') throw new Error('Invalid API string');
  return value;
}

function number(value: unknown): number {
  if (typeof value !== 'number' || !Number.isSafeInteger(value)) throw new Error('Invalid API integer');
  return value;
}

function boolean(value: unknown): boolean {
  if (typeof value !== 'boolean') throw new Error('Invalid API boolean');
  return value;
}

export function sessionFrom(value: unknown): Session {
  const data = record(value);
  const role = text(data.role);
  if (role !== 'desktop' && role !== 'browser') throw new Error('Unknown host role');
  return { role, csrf: text(data.csrf), smoke: boolean(data.smoke), expiresAt: text(data.expiresAt) };
}

export function stateFrom(value: unknown): State {
  const data = record(value);
  const browser = record(data.browser);
  return {
    revision: number(data.revision), checks: number(data.checks), closeRequested: boolean(data.closeRequested),
    browser: {
      running: boolean(browser.running), url: text(browser.url), listen: text(browser.listen),
      connections: number(browser.connections), error: text(browser.error), accessFile: text(browser.accessFile),
    },
  };
}

export function catalogEventRevision(value: unknown): number {
  const data = record(value);
  return number(data.catalogRevision === undefined ? data.revision : data.catalogRevision);
}

export function jobEventRevision(value: unknown): number {
  const data = record(value);
  return data.jobRevision === undefined ? catalogEventRevision(value) : number(data.jobRevision);
}

export type ChangeKind = 'label' | 'album' | 'title';
export type ChangeDirection = 'undo' | 'redo';
export type ChangeFilters = { kind?: ChangeKind | ''; photo?: string; target?: string };
export type LibraryChange = {
  id: string;
  kind: string;
  summary: string;
  createdAt: string;
  count: number;
  direction: ChangeDirection | '';
  version: string;
};
export type ChangesPage = { changes: LibraryChange[]; next: string };
type ChangeReplay = { id: string; direction: ChangeDirection; version: string };
export type ChangeReceipt = { changed: number; skipped: number };
export type ChangeStack = {version: string; undo: string; redo: string};
export type PhotoHistoryEvent = {
  id: string; actor: string; createdAt: string; kind: string; direction: string;
  summary: string; before: string; after: string; canRestore: boolean;
};
export type HistorySide = 'before' | 'after';

function changeReceipt(value: unknown): ChangeReceipt {
  const result = record(value);
  return { changed: changeCount(result.changed), skipped: changeCount(result.skipped) };
}

function changeCount(value: unknown): number {
  const count = number(value);
  if (count < 0) throw new Error('Invalid change count');
  return count;
}

function changesFrom(value: unknown): ChangesPage {
  const data = record(value);
  const next = text(data.next);
  if ((next && !/^[0-9]+$/.test(next)) || !Array.isArray(data.changes)) throw new Error('Invalid changes page');
  const ids = new Set<string>();
  const changes = data.changes.map((value: unknown): LibraryChange => {
    const row = record(value);
    const id = text(row.id);
    const direction = text(row.direction);
    const version = text(row.version);
    if (!id || ids.has(id) || (direction !== '' && direction !== 'undo' && direction !== 'redo') || (direction && !version)) {
      throw new Error('Invalid change entry');
    }
    ids.add(id);
    return {
      id, direction, version, kind: text(row.kind), summary: text(row.summary),
      createdAt: text(row.createdAt), count: changeCount(row.count),
    };
  });
  return { changes, next };
}

export async function request(path: string, method = 'GET', body?: object, csrf?: string, changeGroup?: string): Promise<unknown> {
  const headers: Record<string, string> = {};
  if (body !== undefined) headers['Content-Type'] = 'application/json';
  if (csrf) headers['X-Piclib-CSRF'] = csrf;
  if (changeGroup) headers['X-Piclib-Change-Group'] = changeGroup;
  const response = await fetch('/api/v1/' + path, {
    method, headers, credentials: 'same-origin',
    ...(body === undefined ? {} : { body: JSON.stringify(body) }),
  });
  const value: unknown = await response.json();
  if (!response.ok) {
    const data = record(value);
    throw new APIError(typeof data.error === 'string' ? data.error : `HTTP ${response.status}`, response.status, response.headers.get('X-Piclib-Host') ?? '', typeof data.code === 'string' ? data.code : '', typeof data.requestId === 'string' ? data.requestId : '',data.progress??(path.startsWith('archives/')&&typeof data.state==='string'?value:undefined));
  }
  return value;
}

export class Client {
  readonly session: Session;
  readonly library: LibraryClient;
  private role = 'owner';
  private principal = '';
  private readonly reads = new Map<string, Promise<unknown>>();
  private readonly invalidations = new Set<() => void>();
  private readonly jobInvalidations = new Set<() => void>();
  subscribeInvalidation(listener: () => void): () => void {
    this.invalidations.add(listener);
    return () => { this.invalidations.delete(listener); };
  }
  subscribeJobInvalidation(listener: () => void): () => void {
    this.jobInvalidations.add(listener);
    return () => { this.jobInvalidations.delete(listener); };
  }
  invalidateReads(): void { this.reads.clear(); }
  invalidateJobReads(): void {
    for (const key of this.reads.keys()) {
      if (/^(jobs|scans|drive|operations|uploads|archives|preservation|library\/(roots|statistics))\b/.test(key)) {
        this.reads.delete(key);
      }
    }
  }
  invalidate(): void {
    // Reads started before an invalidation must not satisfy a fresh snapshot.
    this.invalidateReads();
    for (const listener of this.invalidations) listener();
  }
  invalidateJobs(): void {
    this.invalidateJobReads();
    for (const listener of this.jobInvalidations) listener();
  }
  private read(path: string): Promise<unknown> {
    const existing = this.reads.get(path);
    if (existing) return existing;
    const pending = request(path, 'GET', undefined, this.session.csrf).finally(() => {
      if (this.reads.get(path) === pending) this.reads.delete(path);
    });
    this.reads.set(path, pending);
    return pending;
  }
  private roleChanged: (() => void) | undefined;
  private subscribeRole = createSubscriber(update => { this.roleChanged = update; return () => { this.roleChanged = undefined; }; });
  get accessRole(): string { this.subscribeRole(); return this.role; }
  set accessRole(value: string) { if (this.role !== value) { this.reads.clear(); this.role = value; this.roleChanged?.(); } }
  get principalId(): string { this.subscribeRole(); return this.principal; }
  set principalId(value: string) { if (this.principal !== value) { this.reads.clear(); this.principal = value; this.roleChanged?.(); } }
  get canEdit(): boolean { return this.accessRole === 'owner' || this.accessRole === 'editor'; }
  get isOwner(): boolean { return this.accessRole === 'owner'; }
  setCapabilities(caps: Pick<Capabilities, 'accessRole' | 'principalId'>): void {
    this.principalId = caps.principalId;
    this.accessRole = caps.accessRole;
  }
  canControlJob(job: Pick<JobDTO, 'actorId'>): boolean {
    return this.isOwner || this.accessRole === 'editor' && !!this.principalId && this.principalId === job.actorId;
  }
  constructor(session: Session) {
    this.session = session;
    this.library = new LibraryClient((path, method, body) => (method ?? 'GET') === 'GET'
      ? this.read(path) : request(path, method, body, this.session.csrf));
  }
  async state(): Promise<State> { return stateFrom(await this.read('state')); }
  async currentSession(): Promise<Session> { return sessionFrom(await this.read('session')); }
  async changes(before = '', filters: ChangeFilters = {}): Promise<ChangesPage> {
    const query = new URLSearchParams();
    if (before) query.set('before', before);
    if (filters.kind) query.set('kind', filters.kind);
    if (filters.photo) query.set('photo', filters.photo);
    if (filters.target) query.set('target', filters.target);
    const params = query.toString();
    return changesFrom(await this.read(`library/changes${params ? `?${params}` : ''}`));
  }
  async replayChange({ id, direction, version }: ChangeReplay): Promise<ChangeReceipt> {
    return changeReceipt(await request('library/changes', 'POST', { id, direction, version }, this.session.csrf));
  }
  async changeStack(): Promise<ChangeStack> {
    const data = record(await this.read('library/changes/stack'));
    const version = text(data.version);
    if (!version) throw Error('Invalid undo/redo stack version');
    return {version, undo: text(data.undo), redo: text(data.redo)};
  }
  async replayStack(version: string, direction: ChangeDirection): Promise<ChangeReceipt> {
    return changeReceipt(await request('library/changes/stack', 'POST', {version, direction}, this.session.csrf));
  }
  async photoHistory(photo: string, before = ''): Promise<{events: PhotoHistoryEvent[]; next: string}> {
    const query = before ? `?${new URLSearchParams({before})}` : '';
    const data = record(await this.read(`library/photos/${encodeURIComponent(photo)}/history${query}`));
    if (!Array.isArray(data.events)) throw Error('Invalid photo history');
    const events = data.events.map((value: unknown) => {
      const event = record(value);
      if (typeof event.canRestore !== 'boolean') throw Error('Invalid restore availability');
      return {
        id: text(event.id), actor: text(event.actor), createdAt: text(event.createdAt), kind: text(event.kind),
        direction: text(event.direction), summary: text(event.summary), before: text(event.before),
        after: text(event.after), canRestore: event.canRestore,
      };
    });
    return {events, next: text(data.next)};
  }
  async restorePhotoHistory(photo: string, id: string, side: HistorySide, expectedRevision: string): Promise<ChangeReceipt> {
    return changeReceipt(await request(`library/photos/${encodeURIComponent(photo)}/history`, 'POST', {id, side, expectedRevision}, this.session.csrf));
  }
  async mutateGroupedTags(input: TagMutationCommand, group: string) {
    return parseTagMutationDTO(await request('tags/mutate', 'POST', input, this.session.csrf, group));
  }
  async prototype(): Promise<PrototypeInfo> {
    if (!this.isOwner) return { enabled: false, count: 0, album: 0, progress: 0, intent: '', smoke: false };
    return prototypeInfo(await this.read('prototype'));
  }
  async uploadChunk(id:string,offset:string,chunk:Blob,hash:string):Promise<UploadDTO>{
    const response=await fetch('/api/v1/uploads/'+encodeURIComponent(id)+'/chunk',{method:'POST',credentials:'same-origin',headers:{'Content-Type':'application/octet-stream','X-Piclib-CSRF':this.session.csrf,'X-Piclib-Offset':offset,'X-Piclib-SHA256':hash},body:chunk});
    const value:unknown=await response.json();
    if(!response.ok){const data=record(value);throw new APIError(typeof data.error==='string'?data.error:`HTTP ${response.status}`,response.status,response.headers.get('X-Piclib-Host')??'')}
    return parseUploadDTO(value);
  }
  async archiveParts(id:string,parts:{number:number;file:File}[]):Promise<ArchiveDTO>{
    const body=new FormData();
    for(const part of parts)body.append('part-'+part.number,part.file);
    const response=await fetch('/api/v1/archives/'+encodeURIComponent(id)+'/parts',{method:'POST',credentials:'same-origin',headers:{'X-Piclib-CSRF':this.session.csrf},body});
    const value:unknown=await response.json();
    if(!response.ok){
      const data=record(value);
      throw new APIError(typeof data.error==='string'?data.error:`HTTP ${response.status}`,response.status,response.headers.get('X-Piclib-Host')??'','','',typeof data.state==='string'?value:undefined);
    }
    return parseArchiveDTO(value);
  }
  async command(path: string, body: object = {}): Promise<State> {
    return stateFrom(await request(path, 'POST', body, this.session.csrf));
  }
}
