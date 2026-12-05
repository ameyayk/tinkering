
# Introduction

This is a specification to create a Todo app.The models section models the entity properties,specifications describe the business flows and the tech stack describes the tooling needed to create this. 
This purely talks about the backend specifications.For the frontend - it will be a different iteration

# Models
1. A todo can have the following attributes
- Title
- Summary
- Assignee
- Created At (timestamp)
- Updated At (timestamp)
- Status
- Due By(timestamp)

2. Users can have the following attributes
- Email
- userName
- Role.



# Specifications
1. An Admin user is seeded.Assume that the admin user has the credentials.In the subsequent iterations - we will see how it can be 
2. A normal user can login using the standard OAuth providers.
3. A user can create a todo.Details of the Todo are in the models.
4. A Todo can have the following lifecyle
- Created
- In Progress
- Blocked
- Done
Appropriate values should be reflected in the status field.
5. A normal user can only create a todo making themselves the default assignee
6. Only an admin has the rights to assign the ticket from one assignee to others
7. The admin user has an access to a reporting tab where they can pull in report


# Query Patterns
## Normal user
- Get all todos.
- filter by respective status.
- Fetch all Todos that are due by a particular date.

## Admin user
- Given a user fetch the count of todos for a particular user bucketed by the the their aging bucket.the age of a todo can be calculated as 
the time difference between current time and createdAt.This will only be applicable for the all tasks which dont have a status as done.



# Tech Stack
1. Use Go as the backend
2. Have a backing store for persisting the data.Give me 2 choices for the data store.One being a NoSQL DB and another being a SQL DB like MariaDB.I will decide upon reviewing the data model.


# Security concerns 
1. Add authorization on roles and avoid IDOR.A user should not be able to see other user's todo
2. Users should not have access to admin APIs
3. Add an ability to revoke tokens without waiting for the short lived TTL to expire.This may incur a cost of a DB lookup.Use a NoSQL DB for that.Maintain a token blacklist that only the admin can mutate.This should also be an API for the admin.The admin typically can revoke a session by entering a username of the user already logged in.No user tokens should be input by the API
4. Add a logout API for all users (admin and normal users)
5. Similar to the revoke feature - add a disable account feature where the user with a particular identity wont be able to login ever.

# Plan Output
1. The output I need is not a working code right away.To review this correctly i need
- A openswagger.json which demonstrates the API - store it in `API-Specs/` with name api.json
- A sql file modelling the datastore. - store it in`DB-specs`  with name `model.sql`
- A specifification of the aerospike schema - store it in `DB-specs` with `aerospike-model` as the file name


