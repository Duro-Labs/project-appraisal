import { useEffect, useState } from 'react';
import { ApiContext, http } from './api/client';
import { EnvironmentView } from './environment/EnvironmentView';
import { SessionsView } from './sessions/SessionsView';

type Route = 'sessions' | 'environment';
function routeFromHash(): Route { return window.location.hash.startsWith('#/environment') ? 'environment' : 'sessions'; }

export function App() {
  const [route, setRoute] = useState<Route>(routeFromHash);
  useEffect(() => {
    const sync = () => setRoute(routeFromHash());
    window.addEventListener('hashchange', sync);
    return () => window.removeEventListener('hashchange', sync);
  }, []);
  const navigate = (next: Route) => {
    window.location.hash = `#/${next}`;
    setRoute(next);
  };
  return <ApiContext.Provider value={http}>
    <header className="app-header">
      <strong>Project appraisal</strong>
      <nav aria-label="Main">
        <button aria-current={route === 'sessions' ? 'page' : undefined} onClick={() => navigate('sessions')}>Sessions</button>
        <button aria-current={route === 'environment' ? 'page' : undefined} onClick={() => navigate('environment')}>Environment</button>
      </nav>
      <a href="/legacy">Files (legacy)</a>
    </header>
    <main>{route === 'environment' ? <EnvironmentView /> : <SessionsView />}</main>
  </ApiContext.Provider>;
}
