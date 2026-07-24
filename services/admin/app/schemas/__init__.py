from pydantic import BaseModel


class DataResponse[T](BaseModel):
    data: T | None = None
    error: str | None = None
