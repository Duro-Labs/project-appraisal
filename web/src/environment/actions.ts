import type { ActionRequest } from '../api/types';

export const opLabels: Record<string, string> = {
  mkdir: 'create folder', write: 'write', replace: 'replace', link: 'link', remove: 'remove', rmdir: 'remove folder',
  remove_tree: 'remove folder and contents', exclude: 'update git exclude', save_version: 'save as new version',
  restore: 'restore', copy_in: 'replace link with a copy',
  config: 'write config', claim_entry: 'claim hook entry', insert_entry: 'add hook entry', remove_entry: 'remove hook entry',
  replace_entry: 'replace hook entry', adopt_entry: 'record hook entry',
  insert_setting: 'add setting', remove_setting: 'remove setting', claim_setting: 'claim setting', replace_setting: 'replace setting', adopt_setting: 'record setting', claim_block: 'claim rule', adopt_block: 'record rule block',
  memory_file: 'write memory file', memory_index: 'edit memory index', claim_memory: 'claim memory', claim_line: 'claim index line',
  adopt_memory: 'record memory', adopt_line: 'record index line',
  set_source: 'set edit location', clear_source: 'clear edit location', follow_source: 'follow edit location', use_version: 'use version',
};
export const actionLabels: Record<string, string> = {
  make_global: 'Make global', add_to_project: 'Add to project', deactivate: 'Deactivate', choose_version: 'Use version',
  adopt_drift: 'Adopt drift', revert_drift: 'Revert drift', take_over: 'Take over', restore_backup: 'Restore backup',
  set_source: 'Set edit location', follow_source: 'Follow source', update_from_source: 'Update from source',
  exclude: 'Exclude from project', unexclude: 'Undo exclusion',
};
export function request(action: string, fields: Partial<ActionRequest>): ActionRequest {
  return { Action: action, DryRun: false, ItemID: 0, WorkspaceID: 0, VersionID: 0, Tools: [], Path: '', Kind: '', Run: '', Expect: '', ...fields };
}
