import {
  createDesktopVideoWorkerHandler,
  type DesktopWorkerScope,
} from './desktopVideoWorkerCore.ts';

createDesktopVideoWorkerHandler(self as unknown as DesktopWorkerScope);
