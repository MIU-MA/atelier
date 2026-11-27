export async function api<T = void>(path: string, method = 'GET', body?: unknown): Promise<T> {
  const response = await fetch('/api/v1' + path, {
    method, headers: body === undefined ? undefined : {'Content-Type': 'application/json'},
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (!response.ok) {
    const data = await response.json().catch(() => ({}));
    if (response.status === 401 && !path.startsWith('/auth/')) {
      window.dispatchEvent(new Event('atelier-session-expired'));
    }
    throw new Error(data.error || '请求未完成，请重试');
  }
  if (response.status === 204) return undefined as T;
  return response.json();
}

export async function uploadFile(task: string, file: File, report: (p: number) => void) {
  if (file.size > 200 * 1024 * 1024) throw new Error('单个文件不能超过 200 MiB');
  const upload = crypto.randomUUID().replaceAll('-', '');
  const chunkSize = 2 * 1024 * 1024;
  for (let offset = 0; offset === 0 || offset < file.size; offset += chunkSize) {
    const block = file.slice(offset, offset + chunkSize);
    const hash = new Uint8Array(await crypto.subtle.digest('SHA-256', await block.arrayBuffer()));
    const sha256 = Array.from(hash, byte => byte.toString(16).padStart(2, '0')).join('');
    const params = new URLSearchParams({name: file.name, upload, offset: String(offset), size: String(file.size)});
    const response = await fetch('/api/v1/tasks/' + task + '/files/upload?' + params, {
      method: 'POST', body: block, headers: {'X-Chunk-SHA256': sha256},
    });
    if (response.status === 401) window.dispatchEvent(new Event('atelier-session-expired'));
    if (!response.ok) {
      const data = await response.json().catch(() => ({}));
      throw new Error(data.error || '上传失败');
    }
    const result = await response.json();
    report(file.size === 0 ? 100 : Math.round((offset + block.size) / file.size * 100));
    if (result.done) return;
  }
  throw new Error('服务器未确认文件落盘');
}

export const errorText = (error: unknown) => error instanceof Error ? error.message : '操作未完成';
