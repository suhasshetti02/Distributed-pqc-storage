import { Outlet, NavLink, useLocation } from 'react-router-dom'
import { Sidebar } from './Sidebar'
import { workspaces, fileSelection } from './workspaces'
import { useState, useEffect } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { api } from '../../api/client'
import type { SystemEvent } from '../../types'
export function AppLayout() {
  const { pathname, search } = useLocation(),
    cache = useQueryClient()
  const [events, set] = useState<SystemEvent[]>([])
  useEffect(
    () =>
      api.subscribeEvents((event) => {
        set((old) => [event, ...old].slice(0, 150))
        void cache.invalidateQueries({ queryKey: ['fabric'] })
      }),
    [cache],
  )
  const workspace = workspaces.find(({ pages }) =>
    pages.some(({ path }) => path === pathname),
  )
  return (
    <>
      <Sidebar />
      <main key={pathname} className="workspace">
        {workspace && workspace.pages.length > 1 && (
          <nav className="subtabs" aria-label={workspace.title + ' pages'}>
            {workspace.pages.map(({ path, title }) => (
              <NavLink key={path} to={fileSelection(path, search)}>
                {title}
              </NavLink>
            ))}
          </nav>
        )}
        <Outlet context={{ events }} />
      </main>
    </>
  )
}
