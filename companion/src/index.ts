// The Worker's entry. Only the handler is exported here: the runtime takes every export of the main
// module for an entry point and refuses anything else. The code is in app.ts, which the tests import.
import { type Env, handle } from "./app.ts";

export default {
  fetch: (request: Request, env: Env) => handle(request, env),
} satisfies ExportedHandler<Env>;
