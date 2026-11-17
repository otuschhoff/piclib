import {describe,expect,it} from 'vitest';
import {defaultRemoteSharing,sharingChanged,sharingValidation} from './remoteSharing';

describe('simple remote sharing configuration',()=>{
  it('defaults to loopback, HTTP 4444, HTTPS 4445 and redirects',()=>{
    expect(defaultRemoteSharing()).toEqual({interfaceId:'localhost',port:4444,allowHTTP:true,enableHTTPS:true,forceHTTPS:true});
    expect(sharingValidation(defaultRemoteSharing())).toBe('');
  });
  it.each([0,-1,65535,65536,4444.5,NaN])('rejects invalid dual-protocol base port %s',port=>{
    expect(sharingValidation({...defaultRemoteSharing(),port})).not.toBe('');
  });
  it('allows the exact port ceilings and single-protocol modes',()=>{
    expect(sharingValidation({...defaultRemoteSharing(),port:65534})).toBe('');
    expect(sharingValidation({...defaultRemoteSharing(),port:65535,enableHTTPS:false,forceHTTPS:false})).toBe('');
    expect(sharingValidation({...defaultRemoteSharing(),allowHTTP:false})).toBe('');
  });
  it('requires an interface, at least one protocol, and TLS for redirects',()=>{
    expect(sharingValidation({...defaultRemoteSharing(),interfaceId:''})).not.toBe('');
    expect(sharingValidation({...defaultRemoteSharing(),allowHTTP:false,enableHTTPS:false,forceHTTPS:false})).not.toBe('');
    expect(sharingValidation({...defaultRemoteSharing(),enableHTTPS:false})).not.toBe('');
  });
  it('compares every user setting without relying on property order',()=>{
    const saved=defaultRemoteSharing();
    expect(sharingChanged({...saved},saved)).toBe(false);
    for(const config of [{...saved,interfaceId:'all'},{...saved,port:5555},{...saved,allowHTTP:false},{...saved,enableHTTPS:false},{...saved,forceHTTPS:false}])expect(sharingChanged(config,saved)).toBe(true);
    const next=defaultRemoteSharing();next.port=5555;expect(saved.port).toBe(4444);
  });
});
