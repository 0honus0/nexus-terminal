import { spawn, type ChildProcess } from 'node:child_process';
import { once } from 'node:events';
import { join } from 'node:path';
import { createInterface } from 'node:readline';
import { fileURLToPath } from 'node:url';

const root = fileURLToPath(new URL('../../', import.meta.url));

/** 测试直接管理编译好的宿主进程。随机端口和临时数据目录在各用例之间隔离。 */
export class GoHost {
	readonly #directory: string;
	#child?: ChildProcess;

	constructor(directory: string) {
		this.#directory = directory;
	}

	async start(): Promise<string> {
		const child = spawn(join(root, 'dist', 'nexus-dev'), [], {
			cwd: root,
			env: { ...process.env, HOST: '127.0.0.1', PORT: '0', PUBLIC_ORIGIN: '', DATA_DIRECTORY: this.#directory },
			stdio: ['ignore', 'pipe', 'inherit'],
		});
		this.#child = child;
		const signal = AbortSignal.timeout(15_000);
		const lines = createInterface({ input: child.stdout, signal });
		const listening = Promise.withResolvers<string>();
		lines.on('line', (line) => {
			try {
				const entry = JSON.parse(line);
				if (entry.msg === 'APP_FAILED') listening.reject(new Error(entry.error));
				if (entry.msg === 'HTTP_LISTENING') {
					listening.resolve(entry.origin);
					lines.close();
				}
			} catch {
				listening.reject(new Error('Unexpected host output: ' + line));
			}
		});
		lines.on('close', () => {
			child.stdout.resume();
			listening.reject(new Error('Go host did not start'));
		});
		child.on('error', listening.reject);
		return listening.promise;
	}

	async close(): Promise<void> {
		const child = this.#child;
		if (!child?.pid || child.exitCode !== null || child.signalCode !== null) return;
		const exited = once(child, 'exit');
		const deadline = setTimeout(() => child.kill('SIGKILL'), 5000);
		try {
			child.kill();
			await exited;
		} finally {
			clearTimeout(deadline);
		}
	}
}
