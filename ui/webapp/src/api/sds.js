const SDS_BASE = '/sds';

// SDS serves X-Midas BLUE files, which it recognizes by these extensions.
const BLUE_FILE = /\.(tmp|prm)$/;

export function isBlueFile(filename) {
  return BLUE_FILE.test(filename);
}

function encodePath(path) {
  return path
    .split('/')
    .filter(Boolean)
    .map((segment) => encodeURIComponent(segment))
    .join('/');
}

function fetchWithSignal(url, signal) {
  return signal ? fetch(url, { signal }) : fetch(url);
}

export async function getLocations({ signal } = {}) {
  const res = await fetchWithSignal(`${SDS_BASE}/fs`, signal);
  if (!res.ok) throw new Error(`Failed to load locations: ${res.status}`);
  const data = await res.json();
  return data.map((loc) => loc.location_name);
}

export async function getFiles(location, path = '', { signal } = {}) {
  const locationPath = encodeURIComponent(location);
  const filePath = encodePath(path);
  const url = filePath
    ? `${SDS_BASE}/fs/${locationPath}/${filePath}`
    : `${SDS_BASE}/fs/${locationPath}/`;
  const res = await fetchWithSignal(url, signal);
  if (!res.ok) throw new Error(`Failed to load files: ${res.status}`);
  return (await res.json()) ?? [];
}

/** Returns a file's size in bytes, or 0 if the server doesn't say. */
export async function getFileSize(url, { signal } = {}) {
  const res = await fetch(url, { method: 'HEAD', signal });
  if (!res.ok) throw new Error(`Failed to check the file size: ${res.status}`);
  return Number(res.headers.get('Content-Length'));
}

export function getFileUrl(file, mode, location) {
  return `${SDS_BASE}/${mode}/${encodeURIComponent(location)}/${encodePath(file)}`;
}
