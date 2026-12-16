import type {
  CreateParams,
  CreateResult,
  DataProvider,
  DeleteManyParams,
  DeleteManyResult,
  DeleteParams,
  DeleteResult,
  GetListParams,
  GetListResult,
  GetManyParams,
  GetManyReferenceParams,
  GetManyReferenceResult,
  GetManyResult,
  GetOneParams,
  GetOneResult,
  RaRecord,
  UpdateManyParams,
  UpdateManyResult,
  UpdateParams,
  UpdateResult,
} from 'react-admin';
import { HttpError } from 'react-admin';
import { httpClient } from './httpClient';
import { fetchTask, fetchTasks, type TaskListQueryFilter } from './tasks';
import type { Task, TaskStatus } from './types';

const RESOURCE_TASKS = 'tasks';

const ensureSupportedResource = (resource: string) => {
  if (resource !== RESOURCE_TASKS) {
    throw new HttpError(`Unsupported resource: ${resource}`, 404);
  }
};

const getList = (params: GetListParams): Promise<GetListResult<Task>> => {
  // react-admin types pagination as optional; every list view here supplies it.
  const { page = 1, perPage = 25 } = params.pagination ?? {};
  return fetchTasks({ filter: params.filter as TaskListQueryFilter | undefined, page, perPage });
};

const getOne = async (params: GetOneParams): Promise<GetOneResult<TaskStatus>> => ({
  data: await fetchTask(String(params.id)),
});

const createTask = async (params: CreateParams): Promise<CreateResult<TaskStatus & RaRecord>> => {
  const { data: payload } = params;

  const { data, status } = await httpClient<TaskStatus>(`/api/v1/${RESOURCE_TASKS}`, {
    method: 'POST',
    body: payload,
  });

  if (!data?.id) {
    throw new HttpError('Task creation did not return an identifier', status, data);
  }

  return { data: data as TaskStatus & RaRecord };
};

const unsupported = (method: string): Promise<never> =>
  Promise.reject(new HttpError(`${method} is not supported by this resource`, 405));

// DataProvider declares every read method generic over RecordType, while this one
// only ever serves `tasks` — ensureSupportedResource rejects anything else. The casts
// below bridge that, and are sound exactly because of that guard.
export const dataProvider: DataProvider = {
  getList: async <RecordType extends RaRecord = any>(resource: string, params: GetListParams) => {
    ensureSupportedResource(resource);
    return (await getList(params)) as unknown as GetListResult<RecordType>;
  },
  getOne: async <RecordType extends RaRecord = any>(resource: string, params: GetOneParams) => {
    ensureSupportedResource(resource);
    return (await getOne(params)) as unknown as GetOneResult<RecordType>;
  },
  getMany: async <RecordType extends RaRecord = any>(resource: string, params: GetManyParams) => {
    ensureSupportedResource(resource);
    const records = await Promise.all(
      params.ids.map(async id => {
        const result = await getOne({ id });
        const typedResult: TaskStatus & RaRecord = {
          ...result.data,
          id: result.data.id ?? id,
        };
        return typedResult;
      }),
    );

    return { data: records } as unknown as GetManyResult<RecordType>;
  },
  getManyReference: async <RecordType extends RaRecord = any>(
    resource: string,
    _params: GetManyReferenceParams,
  ) => {
    ensureSupportedResource(resource);
    return { data: [], total: 0 } as unknown as GetManyReferenceResult<RecordType>;
  },
  create: async <ResultRecordType extends RaRecord = any>(
    resource: string,
    params: CreateParams,
  ) => {
    ensureSupportedResource(resource);
    return (await createTask(params)) as unknown as CreateResult<ResultRecordType>;
  },
  update: (_resource: string, _params: UpdateParams): Promise<UpdateResult> => unsupported('update'),
  updateMany: (_resource: string, _params: UpdateManyParams): Promise<UpdateManyResult> => unsupported('updateMany'),
  delete: (_resource: string, _params: DeleteParams): Promise<DeleteResult> => unsupported('delete'),
  deleteMany: (_resource: string, _params: DeleteManyParams): Promise<DeleteManyResult> => unsupported('deleteMany'),
};
