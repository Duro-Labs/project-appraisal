import { createContext, useContext } from 'react';
import type { ActionRequest, ActionResult, BackupRun, CatalogItem, Decision, Diff, Groups, ItemDetail, SessionDetail, Source, Suggestions, Workspace, WorkspaceItem } from './types';

export type CatalogQuery = { kind: string; tool: string; origin: number };

export interface ApiClient {
  groups(): Promise<Groups>;
  session(id: string): Promise<SessionDetail>;
  decide(list: Decision[]): Promise<Groups>;
  workspaces(): Promise<Workspace[]>;
  workspaceItems(id: number): Promise<WorkspaceItem[]>;
  suggestions(id: number): Promise<Suggestions>;
  catalogItems(query: CatalogQuery): Promise<CatalogItem[]>;
  sources(): Promise<Source[]>;
  item(id: number): Promise<ItemDetail>;
  diff(id: number, a: number, b: number): Promise<Diff>;
  blobText(sha: string): Promise<string>;
  action(req: ActionRequest): Promise<ActionResult>;
  backups(): Promise<BackupRun[]>;
}

async function read<T>(url: string, init?: RequestInit): Promise<T> {
  const response = await fetch(url, init);
  if (!response.ok) throw new Error(await response.text());
  return response.json() as Promise<T>;
}

export const http: ApiClient = {
  groups: () => read<Groups>('/api/groups'),
  session: (id) => read<SessionDetail>(`/api/session?id=${encodeURIComponent(id)}`),
  async decide(list) {
    if (list.length === 0) return this.groups();
    let groups: Groups | undefined;
    for (const decision of list) {
      groups = await read<Groups>('/api/decisions', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(decision),
      });
    }
    return groups!;
  },
  workspaces: () => read<Workspace[]>('/api/workspaces'),
  workspaceItems: (id) => read<WorkspaceItem[]>(`/api/workspaces/${id}/items`),
  suggestions: (id) => read<Suggestions>(`/api/workspaces/${id}/suggestions`),
  catalogItems: (query) => {
    const params = new URLSearchParams({ kind: query.kind, tool: query.tool, origin: String(query.origin) });
    return read<CatalogItem[]>(`/api/catalog/items?${params}`);
  },
  sources: () => read<Source[]>('/api/sources'),
  item: (id) => read<ItemDetail>(`/api/items/${id}`),
  diff: (id, a, b) => read<Diff>(`/api/items/${id}/diff?a=${a}&b=${b}`),
  async blobText(sha) {
    const response = await fetch(`/api/blobs/${encodeURIComponent(sha)}`);
    if (!response.ok) throw new Error(await response.text());
    return response.text();
  },
  action: (req) => read<ActionResult>('/api/actions', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(req),
  }),
  backups: () => read<BackupRun[]>('/api/backups'),
};

export const ApiContext = createContext<ApiClient>(http);
export function useApi(): ApiClient { return useContext(ApiContext); }
