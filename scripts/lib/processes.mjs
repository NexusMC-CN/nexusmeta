import { execFileSync } from 'node:child_process';

/** Stop only this launcher's process tree; bound escalation for ignored signals. */
export function stopOwnedChild(child, signal) {
  if (!child.pid || child.exitCode !== null || child.signalCode !== null) return;
  if (process.platform === 'win32') {
    try {
      execFileSync('taskkill', ['/PID', String(child.pid), '/T', '/F'], { stdio: 'ignore', windowsHide: true, timeout: 5000 });
    } catch {
      child.kill(signal);
    }
    return;
  }
  try { process.kill(-child.pid, signal); }
  catch (error) { if (error.code !== 'ESRCH') throw error; }
  const timer = setTimeout(() => {
    try { process.kill(-child.pid, 'SIGKILL'); }
    catch (error) { if (error.code !== 'ESRCH') process.exitCode = 1; }
  // The HTTP server drains for up to 25 seconds. The pnpm wrapper must leave
  // that window intact before forcing a non-responsive Linux process to stop.
  }, 30000);
  timer.unref();
  child.once('close', () => clearTimeout(timer));
}
