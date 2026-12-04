import type { Diff } from '../api/types';

export function DiffView({ diff }: { diff: Diff }) {
  return <div className="diff-view">{diff.Files.map(file => <section key={file.Path}><h3>{file.Path} — {file.Status}</h3>{file.Note && <p>{file.Note}</p>}{file.Status !== 'same' && (file.Binary ? <p>binary file differs</p> : file.Rows.length > 0 && <table aria-label={`diff ${file.Path}`}><tbody>{file.Rows.map((row, i) => <tr key={i} className={`op-${row.Op}`}><td>{row.LeftLine || ''}</td><td><pre>{row.Left}</pre></td><td>{row.RightLine || ''}</td><td><pre>{row.Right}</pre></td></tr>)}</tbody></table>)}</section>)}</div>;
}
