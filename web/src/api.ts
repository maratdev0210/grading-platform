export type User = { id: string; username: string }

export type Task = {
  taskId: string
  version: number
  title: string
  statement: string
  language: string
  acceptingSubmissions: boolean
  examples: { input: string; expectedOutput: string }[]
}

export type Submission = {
  id: string
  taskId: string
  taskVersion: number
  language: string
  status: string
  verdict: string | null
  score: boolean | null
  createdAt: string
  updatedAt: string
}

export type SubmissionDetail = Submission & {
  source: string
  runId: string
  runStatus: string
  attempt: number
  testSummary?: { passed: number; total: number }
}

type History = { items: Submission[]; limit: number; offset: number }
type Accepted = { id: string; runId: string; status: string }

export class ApiError extends Error {
  constructor(public status: number, message: string, public code: string | null = null) {
    super(message)
  }
}

async function readJSON<T>(response: Response): Promise<T> {
  if (!response.ok) {
    throw new ApiError(response.status, (await response.text()).trim(), response.headers.get('X-Error-Code'))
  }
  return response.json() as Promise<T>
}

export async function getSession(): Promise<User | null> {
  const response = await fetch('/api/session', { cache: 'no-store' })
  if (response.status === 401) return null
  return readJSON<User>(response)
}

export async function login(username: string, password: string): Promise<User> {
  return readJSON<User>(await fetch('/api/session', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username, password }),
  }))
}

export async function logout(): Promise<void> {
  const response = await fetch('/api/session', { method: 'DELETE' })
  if (!response.ok) throw new ApiError(response.status, await response.text())
}

export async function getTask(): Promise<Task> {
  return readJSON<Task>(await fetch('/api/tasks/maximum/versions/1', { cache: 'no-store' }))
}

export async function getHistory(offset: number): Promise<History> {
  return readJSON<History>(await fetch(`/api/submissions?limit=20&offset=${offset}`, { cache: 'no-store' }))
}

export async function getSubmission(id: string): Promise<SubmissionDetail> {
  return readJSON<SubmissionDetail>(await fetch(`/api/submissions/${encodeURIComponent(id)}`, { cache: 'no-store' }))
}

export async function submitSolution(task: Task, source: string, idempotencyKey: string): Promise<Accepted> {
  return readJSON<Accepted>(await fetch('/api/submissions', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      'Idempotency-Key': idempotencyKey,
    },
    body: JSON.stringify({ taskId: task.taskId, taskVersion: task.version, language: 'python', source }),
  }))
}
