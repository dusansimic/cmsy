-- Runs one time, when the data folder of Postgres is new. It makes the login
-- role and the database of cmsy. The role is not a superuser.
\getenv password CMSY_DB_PASSWORD
CREATE ROLE cmsy LOGIN CREATEROLE PASSWORD :'password';
CREATE DATABASE cmsy;
GRANT CREATE ON DATABASE cmsy TO cmsy;
