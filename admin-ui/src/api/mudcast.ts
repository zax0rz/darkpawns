import { http, read } from './http';
import type { components } from './schema';

export type MudcastPolicy = components['schemas']['MUDcastPolicy'];
export type MudcastView = components['schemas']['MUDcastView'];

export const mudcastApi = {
  get: () => read(http.GET('/admin/mudcast')),
  save: (body: MudcastPolicy) => read(http.PUT('/admin/mudcast', { body })),
};
