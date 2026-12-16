import { showcase, cluster, switchCluster } from '../../api/client'
import { ConnectDevice } from './ConnectDevice'
import { useState, useEffect, useRef } from 'react'
import { NavLink, useLocation, Link } from 'react-router-dom'
import { ChevronDown, Menu, LogOut } from 'lucide-react'
import { useAuth } from '../../context/AuthContext'
import { fileSelection, workspaces } from './workspaces'

export function Sidebar() {
  const { user, logout } = useAuth(),
    loc = useLocation()
  const [open, set] = useState(''),
    bar = useRef<HTMLElement>(null)
  useEffect(() => set(''), [loc])
  useEffect(() => {
    function close(e: PointerEvent) {
      if (!bar.current?.contains(e.target as Node)) set('')
    }
    function esc(e: KeyboardEvent) {
      if (e.key === 'Escape') set('')
    }
    document.addEventListener('pointerdown', close)
    document.addEventListener('keydown', esc)
    return () => {
      document.removeEventListener('pointerdown', close)
      document.removeEventListener('keydown', esc)
    }
  }, [])
  const [unified, enable] = useState(cluster !== 'main')
  useEffect(() => {
    if (!showcase) fetch('/trials', {cache:'no-store'}).then(r => enable(r.status === 204)).catch(()=>{})
  }, [])
  const toggle = (s: string) => set(open === s ? '' : s)
  return (
    <header className="topbar" ref={bar}>
      <div className="rail">
        <button
          className="hamb"
          aria-label="Navigation"
          aria-expanded={open === 'mobile'}
          onClick={() => toggle('mobile')}
        >
          <Menu />
        </button>
        <Link to="/" className="wordmark">
          <img width="34" height="34" src="/hydra.svg" alt="" />
          Hydra<span>PQC</span>
        </Link>
        <nav
          aria-label="Workspaces"
          className={open === 'mobile' ? 'shown' : ''}
        >
          {workspaces.map(({ title, icon: Icon, pages }) => {
            const active = pages.some(({ path }) => path === loc.pathname)
            return (
              <NavLink
                key={title}
                className={active ? 'active' : undefined}
                to={fileSelection(pages[0].path, loc.search)}
                aria-current={active ? 'location' : undefined}
              >
                <Icon size={17} />
                {title}
              </NavLink>
            )
          })}
        </nav>
        {showcase && <b className="demo-flag">Demo mode</b>}
        {!showcase && unified && user?.role === 'admin' && (
          <select className={'cluster-choice '+cluster} aria-label="Storage environment"
            value={cluster} onChange={e => switchCluster(e.target.value)}>
            <option value="main">Main — Normal Storage</option>
            <option value="one">Trial One — Single-Node Failure</option>
            <option value="two">Trial Two — Two-Node Failure</option>
          </select>
        )}
        <div className="pop account">
          <button
            aria-label="Account"
            aria-expanded={open === 'user'}
            onClick={() => toggle('user')}
          >
            <b>{user?.username.slice(0, 2).toUpperCase()}</b>
            <ChevronDown size={14} />
          </button>
          {open === 'user' && (
            <div className="fly">
              <small>
                {user?.username} · {user?.role}
              </small>
              {user?.role === 'admin' && cluster === 'main' && <ConnectDevice />}
              <button onClick={logout}>
                <LogOut size={16} />
                Sign out
              </button>
            </div>
          )}
        </div>
      </div>
    </header>
  )
}
