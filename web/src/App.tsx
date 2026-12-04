import { useEffect, useState } from 'react';
import { ApiContext, http } from './api/client';
import { CatalogView } from './catalog/CatalogView';
import { EnvironmentView } from './environment/EnvironmentView';
import { SessionsView } from './sessions/SessionsView';

type Route = 'sessions' | 'catalog' | 'environment';
function routeFromHash(): Route {
  const hash = window.location.hash;
  if (hash.startsWith('#/environment')) return 'environment';
  if (hash.startsWith('#/catalog')) return 'catalog';
  return 'sessions';
}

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
        <button aria-current={route === 'catalog' ? 'page' : undefined} onClick={() => navigate('catalog')}>Catalog</button>
        <button aria-current={route === 'environment' ? 'page' : undefined} onClick={() => navigate('environment')}>Environment</button>
      </nav>
    </header>
    <main>{route === 'environment' ? <EnvironmentView /> : route === 'catalog' ? <CatalogView /> : <SessionsView />}</main>
  </ApiContext.Provider>;
}
