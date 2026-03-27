from pydantic_settings import BaseSettings, SettingsConfigDict


class Settings(BaseSettings):
    DATABASE_URL: str = "postgresql+asyncpg://mihru:changethisinproduction@postgres:5432/mihru"
    SECRET_KEY: str = "changethisinproduction"
    ALGORITHM: str = "HS256"
    ACCESS_TOKEN_EXPIRE_MINUTES: int = 480
    IPAPI_KEY: str = ""
    DEV_EMAIL: str = "79969769+ilgax@users.noreply.github.com"
    DEV_PASSWORD: str = "changethisinproduction"

    model_config = SettingsConfigDict(env_file=".env", env_file_encoding="utf-8")


settings = Settings()
