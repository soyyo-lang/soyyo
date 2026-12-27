-- The same file works on SQLite, PostgreSQL and MySQL.
create table customers (
  id int primary key,
  name varchar(50) not null,
  debt numeric(10,2) not null default 0
);

create table orders (
  id int primary key,
  customer_id int not null,
  item varchar(50) not null,
  total numeric(10,2) not null,
  status varchar(10) not null,
  foreign key (customer_id) references customers (id)
);
