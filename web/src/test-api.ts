import type { ApiClient } from './api/client';

const names: Array<keyof ApiClient> = ['groups', 'session', 'decide', 'workspaces', 'workspaceItems', 'suggestions', 'catalogItems', 'sources', 'item', 'diff', 'blobText', 'action', 'backups'];
export const stubApi = Object.fromEntries(names.map(name => [name, () => Promise.reject(new Error(`not stubbed: ${name}`))])) as unknown as ApiClient;
