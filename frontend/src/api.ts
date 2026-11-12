import type { Session, State } from './contracts';
import { LibraryClient,parseUploadDTO,type UploadDTO } from './contracts';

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
  return { role, csrf: text(data.csrf), smoke: boolean(data.smoke) };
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

export async function request(path: string, method = 'GET', body?: object, csrf?: string): Promise<unknown> {
  const headers: Record<string, string> = {};
  if (body !== undefined) headers['Content-Type'] = 'application/json';
  if (csrf) headers['X-Piclib-CSRF'] = csrf;
  const response = await fetch('/api/v1/' + path, {
    method, headers, credentials: 'same-origin',
    ...(body === undefined ? {} : { body: JSON.stringify(body) }),
  });
  const value: unknown = await response.json();
  if (!response.ok) {
    const data = record(value);
    throw new APIError(typeof data.error === 'string' ? data.error : `HTTP ${response.status}`, response.status, response.headers.get('X-Piclib-Host') ?? '', typeof data.code === 'string' ? data.code : '', typeof data.requestId === 'string' ? data.requestId : '',data.progress);
  }
  return value;
}

export class Client {
  readonly session: Session;
  readonly library: LibraryClient;
  constructor(session: Session) {
    this.session = session;
    this.library = new LibraryClient((path, method, body) => request(path, method, body, this.session.csrf));
  }
  async state(): Promise<State> { return stateFrom(await request('state')); }
  async uploadChunk(id:string,offset:string,chunk:Blob,hash:string):Promise<UploadDTO>{
    const response=await fetch('/api/v1/uploads/'+encodeURIComponent(id)+'/chunk',{method:'POST',credentials:'same-origin',headers:{'Content-Type':'application/octet-stream','X-Piclib-CSRF':this.session.csrf,'X-Piclib-Offset':offset,'X-Piclib-SHA256':hash},body:chunk});
    const value:unknown=await response.json();
    if(!response.ok){const data=record(value);throw new APIError(typeof data.error==='string'?data.error:`HTTP ${response.status}`,response.status,response.headers.get('X-Piclib-Host')??'')}
    return parseUploadDTO(value);
  }
  async command(path: string, body: object = {}): Promise<State> {
    return stateFrom(await request(path, 'POST', body, this.session.csrf));
  }
}
