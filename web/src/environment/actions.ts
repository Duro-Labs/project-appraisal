import type { ActionRequest } from '../api/types';

export const opLabels: Record<string, string> = {
  mkdir: 'create folder', write: 'write', replace: 'replace', link: 'link', remove: 'remove', rmdir: 'remove folder',
  remove_tree: 'remove folder and contents', exclude: 'update git exclude', save_version: 'save as new version',
  restore: 'restore', copy_in: 'replace link with a copy',
};
export const actionLabels: Record<string, string> = {
  make_global: 'Make global', add_to_project: 'Add to project', deactivate: 'Deactivate', choose_version: 'Use version',
  adopt_drift: 'Adopt drift', revert_drift: 'Revert drift', take_over: 'Take over skills', restore_backup: 'Restore backup',
};
export function request(action: string, fields: Partial<ActionRequest>): ActionRequest {
  return { Action: action, DryRun: false, ItemID: 0, WorkspaceID: 0, VersionID: 0, Tools: [], Path: '', Kind: '', Run: '', ...fields };
}
