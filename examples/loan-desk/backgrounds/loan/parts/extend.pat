on click
  set loan to the current record
  if orZero(loan.extensions) >= 2 then
    notify "This loan has already been extended twice"
    return
  end if
  -- An overdue loan is extended from today, not from the missed due date.
  set start to loan.dueDate
  if daysLeft(loan) < 0 then
    set start to the date
  end if
  set newDue to date.addDays(start, 7)
  if not confirm("Extend until " & date.format(newDue, "dddd D MMMM") & "?") then
    return
  end if
  set loan.dueDate to newDue
  set loan.extensions to orZero(loan.extensions) + 1
  try
    save loan
    notify "Now due back " & date.format(newDue, "dddd D MMMM")
  catch err
    notify "Could not extend: " & err.message
  end try
  send openCard
end click
