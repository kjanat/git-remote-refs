#!/usr/bin/env node
import { createRequire } from 'node:module';
import { getRef, listRefs, peel, type Ref, resolve } from './native.js';

const { arg, cli, CLIError, command, flag } = await import('@kjanat/dreamcli').catch(error => {
	if (error.code !== 'ERR_MODULE_NOT_FOUND') throw error;
	console.error(
		'git-remote-refs requires @kjanat/dreamcli for the CLI. Reinstall with npm install --include=optional git-remote-refs.',
	);
	process.exit(1);
});

const repo = arg.string().describe('GitHub owner/repo or a Git HTTP(S) URL');
const peeled = flag.boolean().alias('p').describe('Prefer the advertised tag target over the tag ID');

function repository(value: string) {
	if (/^[\w.-]+\/[\w.-]+$/.test(value)) return 'https://github.com/' + value.replace(/\.git$/, '') + '.git';
	return value;
}

async function lookup(url: string, name: string): Promise<Ref & { name: string | null }> {
	if (name === 'HEAD' || name.startsWith('refs/')) {
		const ref = await getRef(url, name);
		if (ref) return { name, ...ref };
	} else {
		const result = await resolve(url, name);
		if (result.kind === 'ref') return { name: result.name, ...result.ref };
		if (result.kind === 'object') return { name: null, oid: result.oid };
		if (result.kind === 'incomplete') throw new CLIError('Incomplete ref listing for ' + name, { code: 'INCOMPLETE' });
	}
	throw new CLIError('No matching ref for ' + name, { code: 'NOT_FOUND', exitCode: 2 });
}

const get = command('get')
	.description('Print one object ID without fetching a packfile')
	.arg('repo', repo)
	.arg('name', arg.string().optional().describe('Branch, tag, full ref or object ID (default HEAD)'))
	.flag('tag', flag.boolean().alias('t').describe('Look up a tag by its exact short name'))
	.flag('branch', flag.boolean().alias('b').describe('Look up a branch by its exact short name'))
	.flag('peeled', peeled)
	.example(({ name }) => `${name} get kjanat/actionlint v1.17.1 --peeled`, 'Print the release target')
	.action(async ({ args, flags, out }) => {
		if (flags.tag && flags.branch) {
			throw new CLIError('Choose either --tag or --branch.', { code: 'INVALID_ARGUMENT', exitCode: 2 });
		}
		if ((flags.tag || flags.branch) && !args.name) {
			throw new CLIError('Supply a name with --tag or --branch.', { code: 'INVALID_ARGUMENT', exitCode: 2 });
		}
		const prefix = flags.tag ? 'refs/tags/' : flags.branch ? 'refs/heads/' : '';
		const ref = await lookup(repository(args.repo), prefix + (args.name ?? 'HEAD'));
		const id = flags.peeled ? ref.peeled ?? ref.oid : ref.oid;
		if (out.jsonMode) out.json({ ...ref, id });
		else out.log(id);
	});

const list = command('list')
	.alias('ls')
	.description('List advertised IDs and ref names without fetching objects')
	.arg('repo', repo)
	.arg('prefix', arg.string().optional().describe('Literal prefix, relative to --tags or --branches'))
	.flag('tags', flag.boolean().alias('t').describe('Include tags'))
	.flag('branches', flag.boolean().alias('b').describe('Include branches'))
	.flag('names', flag.boolean().alias('n').describe('Print names only, removing the selected namespace'))
	.flag('peeled', peeled)
	.example(({ name }) => `${name} list kjanat/actionlint v1. --tags --names`, 'Find v1 tags')
	.action(async ({ args, flags, out }) => {
		const namespaces: string[] = [];
		if (flags.tags) namespaces.push('refs/tags/');
		if (flags.branches) namespaces.push('refs/heads/');
		if (!namespaces.length) namespaces.push('');
		const prefixes = namespaces.map(ns => ns + (args.prefix ?? '')).filter(Boolean);
		const { refs, unborn } = await listRefs(repository(args.repo), { prefixes });
		if (flags.names) {
			const skip = namespaces.length === 1 ? namespaces[0]!.length : 0;
			const names = [...refs.keys(), ...unborn.keys()].map(name => name.slice(skip));
			if (out.jsonMode) out.json(names);
			else for (const name of names) out.log(name);
			return;
		}
		const rows = [];
		for (const [name, ref] of refs) {
			const id = flags.peeled ? ref.peeled ?? ref.oid : ref.oid;
			if (out.jsonMode) rows.push({ name, ...ref, id });
			else out.log(id + '\t' + name);
		}
		for (const [name, symrefTarget] of unborn) {
			if (out.jsonMode) rows.push({ name, symrefTarget, id: null });
			else out.log('unborn\t' + name);
		}
		if (out.jsonMode) out.json(rows);
	});

const follow = command('peel')
	.description('Fetch and verify objects, following tags to their final target')
	.arg('repo', repo)
	.arg('name', arg.string().describe('Branch, tag, full ref or object ID'))
	.action(async ({ args, out }) => {
		const url = repository(args.repo);
		const { oid } = await lookup(url, args.name);
		const { chain, target } = await peel(url, oid);
		if (out.jsonMode) out.json(chain.map(({ kind, oid }) => ({ kind, oid })));
		else out.log(target.oid);
	});

const program = cli('git-remote-refs')
	.version(createRequire(import.meta.url)('./package.json').version)
	.description('Inspect remote Git refs without cloning')
	.command(get)
	.command(list)
	.command(follow)
	.completions({ as: 'flag' });

const argv = process.argv.slice();
// Route the legacy command through the flag without advertising a second command.
if (argv[2] === 'completions') argv[2] = '--completions';
if (!argv.some(arg => arg === '--completions' || arg.startsWith('--completions='))) {
	await program.run();
}

const { createAdapter } = await import('@kjanat/dreamcli/runtime');
const adapter = createAdapter();
await program.run({
	adapter: {
		...adapter,
		argv,
		// DreamCLI 5.8 still prints subcommand examples in the script header.
		stdout: text => adapter.stdout(text.replace(/^(#.*?git-remote-refs )completions /gm, '$1--completions ')),
	},
});
