import './style.css';
import { cachePanel } from './cache';
import { type CacheData, load, type OverheadData, type RouterData, type TraceData } from './data';
import { byId, megabytes } from './dom';
import { startGateway } from './gateway';
import { overheadPanel } from './overhead';
import { routerPanel } from './router';
import { tracePanel } from './trace';

const status = byId('gateway-status', HTMLParagraphElement);
const report = (err: unknown) => {
  status.classList.add('error');
  status.textContent = `Something did not load: ${err instanceof Error ? err.message : String(err)}`;
};

status.textContent = 'Loading the gateway…';
const gateway = startGateway();
gateway.then(() => {
  status.textContent = `The gateway is running in this tab (${megabytes(__GATEWAY_BYTES__)} of WebAssembly before compression).`;
}, report);

load<CacheData>('cache').then((d) => { cachePanel(d, gateway); }).catch(report);
load<RouterData>('router').then((d) => { routerPanel(d, gateway); }).catch(report);
load<TraceData>('trace').then((d) => { tracePanel(d); }).catch(report);
load<OverheadData>('overhead').then((d) => { overheadPanel(d); }).catch(report);
