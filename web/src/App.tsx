import { useEffect, useRef, useState, type FormEvent } from 'react'
import {
  ApiError, getHistory, getSession, getSubmission, getTask, login, logout, submitSolution,
  type Submission, type SubmissionDetail, type Task, type User,
} from './api'

const starterCode = `n = int(input())
numbers = list(map(int, input().split()))

# Напишите решение здесь
`

type EditorState = { source: string; pendingKey: string | null }

function editorStorageKey(user: User, task: Task): string {
  return `grading-platform:editor:${user.id}:${task.taskId}:${task.version}`
}

function readEditorState(user: User, task: Task): EditorState {
  try {
    const saved = sessionStorage.getItem(editorStorageKey(user, task))
    if (saved) {
      const state: unknown = JSON.parse(saved)
      if (state && typeof state === 'object' && 'source' in state && typeof state.source === 'string') {
        const pendingKey = 'pendingKey' in state && typeof state.pendingKey === 'string' ? state.pendingKey : null
        return { source: state.source, pendingKey }
      }
    }
  } catch { /* Storage may be unavailable; the editor remains usable. */ }
  return { source: starterCode, pendingKey: null }
}

function saveEditorState(user: User, task: Task, state: EditorState): void {
  try {
    sessionStorage.setItem(editorStorageKey(user, task), JSON.stringify(state))
  } catch { /* Storage may be unavailable; submitting still works in this tab. */ }
}

const statusNames: Record<string, string> = {
  queued: 'В очереди',
  running: 'Проверяется',
  completed: 'Проверено',
  technical_error: 'Техническая ошибка',
}

const verdictNames: Record<string, string> = {
  accepted: 'Принято',
  wrong_answer: 'Неверный ответ',
  runtime_error: 'Ошибка выполнения',
  time_limit: 'Превышено время',
  memory_limit: 'Превышена память',
  output_limit: 'Превышен вывод',
  technical_error: 'Техническая ошибка',
}

function errorText(error: unknown, fallback: string): string {
  if (error instanceof ApiError) {
    if (error.status === 401) return 'Сессия истекла или данные для входа неверны.'
    if (error.status === 404) return 'Запись не найдена.'
    if (error.status === 409 && error.code === 'task_closed') return 'Приём решений для этой версии закрыт. Перечитайте условие задачи.'
    if (error.status === 409 && error.code === 'idempotency_conflict') return 'Этот ключ отправки уже использован для другого решения.'
    if (error.status === 409) return 'Задача сейчас не принимает это решение. Проверьте условие и повторите попытку.'
    if (error.status === 503) return 'Сервис временно недоступен. Повторите попытку.'
  }
  return fallback
}

function formatTime(value: string): string {
  return new Intl.DateTimeFormat('ru-RU', { dateStyle: 'short', timeStyle: 'short' }).format(new Date(value))
}

function ResultBadge({ item }: { item: Submission | SubmissionDetail }) {
  const label = item.verdict ? verdictNames[item.verdict] ?? item.verdict : statusNames[item.status] ?? item.status
  const tone = item.verdict === 'accepted' ? 'success' : item.status === 'technical_error' || (item.verdict && item.verdict !== 'accepted') ? 'error' : 'pending'
  return <span className={`result-badge ${tone}`}>{label}</span>
}

export function App() {
  const [user, setUser] = useState<User | null | undefined>(undefined)
  const [task, setTask] = useState<Task | null>(null)
  const [taskError, setTaskError] = useState('')
  const [sessionError, setSessionError] = useState('')
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [source, setSource] = useState(starterCode)
  const [history, setHistory] = useState<Submission[]>([])
  const [historyError, setHistoryError] = useState('')
  const [offset, setOffset] = useState(0)
  const [selected, setSelected] = useState<SubmissionDetail | null>(null)
  const [busy, setBusy] = useState<'login' | 'logout' | 'submit' | 'detail' | null>(null)
  const [notice, setNotice] = useState('')
  const pendingRequest = useRef<{ source: string; key: string } | null>(null)
  const sourceBytes = new TextEncoder().encode(source).length

  useEffect(() => {
    if (!user || !task) return
    const saved = readEditorState(user, task)
    setSource(saved.source)
    pendingRequest.current = saved.pendingKey ? { source: saved.source, key: saved.pendingKey } : null
  }, [user?.id, task?.taskId, task?.version])

  useEffect(() => {
    let active = true
    void getTask().then(value => {
      if (active) setTask(value)
    }).catch(error => {
      if (active) setTaskError(errorText(error, 'Не удалось загрузить задачу.'))
    })
    void getSession().then(value => {
      if (active) setUser(value)
    }).catch(error => {
      if (active) {
        setUser(null)
        setSessionError(errorText(error, 'Не удалось проверить сессию.'))
      }
    })
    return () => { active = false }
  }, [])

  useEffect(() => {
    if (!user) return
    let active = true
    const refresh = () => {
      void getHistory(offset).then(page => {
        if (active) {
          setHistory(page.items)
          setHistoryError('')
        }
      }).catch(error => {
        if (active) {
          if (error instanceof ApiError && error.status === 401) setUser(null)
          else setHistoryError(errorText(error, 'Не удалось загрузить историю.'))
        }
      })
    }
    refresh()
    const timer = window.setInterval(refresh, 4000)
    return () => {
      active = false
      window.clearInterval(timer)
    }
  }, [user, offset])

  useEffect(() => {
    if (!selected || !user || selected.status === 'completed' || selected.status === 'technical_error') return
    let active = true
    const timer = window.setInterval(() => {
      void getSubmission(selected.id).then(detail => {
        if (active) setSelected(detail)
      }).catch(() => { /* The history refresh reports service errors. */ })
    }, 4000)
    return () => {
      active = false
      window.clearInterval(timer)
    }
  }, [selected?.id, selected?.status, user])

  useEffect(() => {
    if (!selected) return
    const closeOnEscape = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setSelected(null)
    }
    window.addEventListener('keydown', closeOnEscape)
    return () => window.removeEventListener('keydown', closeOnEscape)
  }, [selected])

  async function handleLogin(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setBusy('login')
    setSessionError('')
    try {
      const signedIn = await login(username.trim(), password)
      setUser(signedIn)
      setPassword('')
      setOffset(0)
    } catch (error) {
      setSessionError(errorText(error, 'Не удалось войти.'))
    } finally {
      setBusy(null)
    }
  }

  async function handleLogout() {
    setBusy('logout')
    try {
      await logout()
      setUser(null)
      setHistory([])
      setSelected(null)
      setNotice('')
      setSource(starterCode)
      pendingRequest.current = null
    } catch (error) {
      setNotice(errorText(error, 'Не удалось выйти из аккаунта.'))
    } finally {
      setBusy(null)
    }
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!task || !user || !task.acceptingSubmissions || sourceBytes === 0 || sourceBytes > 65536) return
    setBusy('submit')
    setNotice('')
    if (!pendingRequest.current || pendingRequest.current.source !== source) {
      pendingRequest.current = { source, key: crypto.randomUUID() }
    }
    const submittedKey = pendingRequest.current.key
    saveEditorState(user, task, { source, pendingKey: submittedKey })
    let accepted: Awaited<ReturnType<typeof submitSolution>>
    try {
      accepted = await submitSolution(task, source, submittedKey)
    } catch (error) {
      if (error instanceof ApiError && error.status === 401) setUser(null)
      if (error instanceof ApiError && error.code === 'task_closed') {
        void getTask().then(value => { setTask(value); setTaskError('') }).catch(refreshError => {
          setTaskError(errorText(refreshError, 'Не удалось обновить условие задачи.'))
        })
      }
      setNotice(errorText(error, 'Не удалось отправить решение. Повторная попытка использует тот же ключ.'))
      setBusy(null)
      return
    }
    if (pendingRequest.current?.key === submittedKey) {
      pendingRequest.current = null
      saveEditorState(user, task, { source, pendingKey: null })
    }
    setNotice('Решение принято. Результат появится в истории после проверки.')
    setOffset(0)
    try {
      const page = await getHistory(0)
      setHistory(page.items)
      setSelected(await getSubmission(accepted.id))
    } catch (error) {
      setNotice('Решение принято, но обновить историю пока не удалось. Она загрузится автоматически.')
    } finally {
      setBusy(null)
    }
  }

  async function openSubmission(id: string) {
    setBusy('detail')
    try {
      setSelected(await getSubmission(id))
    } catch (error) {
      setNotice(errorText(error, 'Не удалось открыть решение.'))
    } finally {
      setBusy(null)
    }
  }

  return (
    <div className="app-shell">
      <header className="topbar">
        <div className="brand"><span className="brand-mark">{'{}'}</span><span>Проверка решений</span></div>
        <div className="topbar-right">
          <span className="environment-pill"><span className="live-dot" /> MVP · Python</span>
          {user && <div className="account"><span className="avatar">{user.username.slice(0, 1).toUpperCase()}</span><span>{user.username}</span><button type="button" className="text-button" onClick={handleLogout} disabled={busy === 'logout'}>Выйти</button></div>}
        </div>
      </header>

      <main className="main-content">
        <section className="intro">
          <div className="eyebrow">ПЛАТФОРМА ДЛЯ ПРОВЕРКИ КОДА</div>
          <h1>Решайте задачу.<br /><span>Проверку мы возьмём на себя.</span></h1>
          <p>Напишите решение на Python, отправьте его на проверку и следите за результатом в истории.</p>
        </section>

        {sessionError && <div className="alert error-alert" role="alert">{sessionError}</div>}
        {notice && <div className="alert notice-alert" role="status">{notice}</div>}

        {user === undefined ? <div className="loading-card">Проверяем сессию…</div> : !user ? (
          <section className="login-panel" aria-labelledby="login-title">
            <div className="login-copy"><div className="section-kicker">ЛИЧНЫЙ КАБИНЕТ</div><h2 id="login-title">Войдите, чтобы отправить решение</h2><p>Используйте учебную учётную запись, созданную для этого проекта.</p></div>
            <form className="login-form" onSubmit={handleLogin}>
              <label>Логин<input autoComplete="username" value={username} onChange={event => setUsername(event.target.value)} required /></label>
              <label>Пароль<input type="password" autoComplete="current-password" value={password} onChange={event => setPassword(event.target.value)} required /></label>
              <button className="primary-button" disabled={busy === 'login'}>{busy === 'login' ? 'Входим…' : 'Войти'}</button>
            </form>
          </section>
        ) : null}

        <div className="workspace-grid">
          <section className="panel task-panel" aria-labelledby="task-title">
            <div className="panel-heading"><div><div className="section-kicker">ЗАДАЧА 01 / 01</div><h2 id="task-title">{task?.title ?? 'Загрузка задачи…'}</h2></div><span className="language-tag">Python</span></div>
            {taskError ? <p className="error-text" role="alert">{taskError}</p> : task ? <>
              <p className="task-statement">{task.statement}</p>
              <div className="task-meta"><span>Версия {task.version}</span><span>{task.acceptingSubmissions ? 'Приём решений открыт' : 'Приём решений закрыт'}</span></div>
              <div className="examples-title">Пример</div>
              {task.examples.map((example, index) => <div className="example-grid" key={index}><div><span className="code-label">ВВОД</span><pre>{example.input}</pre></div><div><span className="code-label">ВЫВОД</span><pre>{example.expectedOutput}</pre></div></div>)}
            </> : <p className="muted">Получаем условие из каталога…</p>}
          </section>

          <section className="panel editor-panel" aria-labelledby="editor-title">
            <div className="panel-heading"><div><div className="section-kicker">ВАШЕ РЕШЕНИЕ</div><h2 id="editor-title">Редактор кода</h2></div><span className="file-name">solution.py</span></div>
            <form className="editor-form" onSubmit={handleSubmit}>
              <label className="sr-only" htmlFor="source-code">Код решения на Python</label>
              <textarea id="source-code" className="code-editor" spellCheck={false} value={source} onChange={event => { const nextSource = event.target.value; setSource(nextSource); pendingRequest.current = null; if (user && task) saveEditorState(user, task, { source: nextSource, pendingKey: null }) }} aria-describedby="source-help" />
              <div className="editor-footer"><div id="source-help" className={sourceBytes > 65536 ? 'error-text' : 'muted'}>{sourceBytes.toLocaleString('ru-RU')} / 65 536 байт</div><button className="primary-button" disabled={!user || !task?.acceptingSubmissions || sourceBytes === 0 || sourceBytes > 65536 || busy === 'submit'}>{busy === 'submit' ? 'Отправляем…' : 'Отправить на проверку'} <span aria-hidden="true">↗</span></button></div>
            </form>
          </section>
        </div>

        {user && <section className="history-section" aria-labelledby="history-title">
          <div className="history-heading"><div><div className="section-kicker">ВАШИ ОТПРАВКИ</div><h2 id="history-title">История решений</h2></div><span className="muted">Обновляется автоматически</span></div>
          {historyError && <p className="error-text" role="alert">{historyError}</p>}
          <div className="history-card">
            {history.length === 0 ? <div className="empty-state">Пока нет отправленных решений. Ваше первое решение появится здесь.</div> : history.map(item => <button type="button" className="history-row" key={item.id} onClick={() => void openSubmission(item.id)} disabled={busy === 'detail'}><div className="history-main"><strong>{item.taskId}</strong><span>Python · версия {item.taskVersion}</span></div><span className="history-time">{formatTime(item.createdAt)}</span><ResultBadge item={item} /><span className="row-arrow" aria-hidden="true">→</span></button>)}
          </div>
          <div className="pagination"><button type="button" className="secondary-button" disabled={offset === 0} onClick={() => setOffset(Math.max(0, offset - 20))}>← Назад</button><span>Страница {Math.floor(offset / 20) + 1}</span><button type="button" className="secondary-button" disabled={history.length < 20} onClick={() => setOffset(offset + 20)}>Далее →</button></div>
        </section>}
      </main>

      {selected && <div className="dialog-backdrop" onClick={() => setSelected(null)}><section className="detail-dialog" role="dialog" aria-modal="true" aria-labelledby="detail-title" onClick={event => event.stopPropagation()}><div className="dialog-header"><div><div className="section-kicker">РЕЗУЛЬТАТ ПРОВЕРКИ</div><h2 id="detail-title">Отправка {selected.id.slice(0, 8)}</h2></div><button type="button" autoFocus className="close-button" aria-label="Закрыть" onClick={() => setSelected(null)}>×</button></div><div className="detail-meta"><ResultBadge item={selected} /><span>{formatTime(selected.createdAt)}</span><span>Попытка {selected.attempt}</span></div>{selected.testSummary && <div className="detail-tests"><strong>Результат тестов</strong><span>Пройдено {selected.testSummary.passed} из {selected.testSummary.total}</span></div>}<div className="examples-title">Исходный код</div><pre className="detail-source">{selected.source}</pre><p className="detail-note">Показана только сводка: входные данные и эталоны скрытых тестов не раскрываются.</p></section></div>}
    </div>
  )
}
