import type {RemoteSharingConfig} from './contracts';

export function defaultRemoteSharing():RemoteSharingConfig{
  return {interfaceId:'localhost',port:4444,allowHTTP:true,enableHTTPS:true,forceHTTPS:true};
}

export function sharingValidation(config:RemoteSharingConfig):string{
  if(!config.interfaceId)return 'Choose an interface to share on.';
  if(!Number.isInteger(config.port)||config.port<1||config.port>(config.enableHTTPS?65534:65535))return config.enableHTTPS?'Choose an HTTP port from 1 to 65534; HTTPS uses the next port.':'Choose an HTTP port from 1 to 65535.';
  if(!config.allowHTTP&&!config.enableHTTPS)return 'Enable HTTP or HTTPS before sharing.';
  if(config.forceHTTPS&&!config.enableHTTPS)return 'Enable HTTPS before forcing HTTPS.';
  return '';
}

export function sharingChanged(config:RemoteSharingConfig,saved:RemoteSharingConfig):boolean{
  return config.interfaceId!==saved.interfaceId||config.port!==saved.port||config.allowHTTP!==saved.allowHTTP||config.enableHTTPS!==saved.enableHTTPS||config.forceHTTPS!==saved.forceHTTPS;
}
