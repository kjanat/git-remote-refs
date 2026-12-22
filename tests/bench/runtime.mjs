import * as client from 'git-remote-refs';
import { run } from './run.mjs';

console.log(await run(client, process.argv[2], fetch));
