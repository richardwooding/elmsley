on click
  set item to the current record
  if item.status is not "available" then
    notify item.name & " is " & item.status & ", so it cannot be lent"
    return
  end if

  set borrower to text.trim(ask "Who is borrowing the " & item.name & "?")
  if borrower is empty then
    return
  end if
  set address to text.trim(ask "What is " & borrower & "'s email address?")
  if address is empty then
    return
  end if
  set teamAnswer to ask "Which team? (Engineering, Marketing, Sales, Product, Comms or Operations)"
  set team to matchTeam(teamAnswer)
  if team is empty then
    notify "Unknown team: " & teamAnswer
    return
  end if

  set limit to orZero(item.maxDays)
  set daysAnswer to ask "For how many days? (up to " & limit & ")"
  if daysAnswer is empty then
    return
  end if
  try
    set days to round(number(text.trim(daysAnswer)))
  catch err
    notify "Please give the number of days as a number, like 7"
    return
  end try
  if days < 1 then
    notify "A loan is at least one day"
    return
  end if
  if days > limit and the user.role is not "manager" then
    notify "The " & item.name & " can be lent for at most " & plural(limit, "day")
      & ". Ask a manager for a longer loan."
    return
  end if

  set loan to new record in "loan"
  set loan.itemTag to item.tag
  set loan.itemName to item.name
  set loan.category to item.category
  set loan.borrower to borrower
  set loan.borrowerEmail to address
  set loan.team to team
  set loan.loanedOn to the date
  set loan.dueDate to date.addDays(the date, days)
  set loan.status to "out"
  set loan.reminders to 0
  set loan.extensions to 0
  -- beforeSave on Loan only checks loans on screen, so check this one here.
  set problem to loanProblem(loan)
  if problem is not empty then
    notify problem
    return
  end if
  try
    save loan
    set item.status to "on-loan"
    save item
  catch err
    notify "Could not check out the " & item.name & ": " & err.message
    return
  end try
  notify item.name & " lent to " & borrower & " until "
    & date.format(loan.dueDate, "dddd D MMMM")
  send openCard
end click

-- matchTeam finds the team an answer names, ignoring case, or empty.
function matchTeam answer
  set wanted to text.lower(text.trim(answer))
  repeat for each team in ["Engineering", "Marketing", "Sales", "Product", "Comms", "Operations"]
    if text.lower(team) is wanted then
      return team
    end if
  end repeat
  return empty
end matchTeam
