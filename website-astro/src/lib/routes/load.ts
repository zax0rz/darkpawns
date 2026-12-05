// Build-time access to the route planner. The data is the same routes.json the
// map downloads, so the Directions page and the map always agree.
import routes from '../../../../website/static/map/routes.json';
import { Planner, type RoutesData } from './planner.ts';

let planner: Planner | undefined;

export function buildPlanner(): Planner {
  planner ??= new Planner(routes as unknown as RoutesData);
  return planner;
}
