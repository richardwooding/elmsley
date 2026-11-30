-- Shared helpers for the loan desk. Every card and background script can
-- call these, because the stack is the last stop on each message path.

-- orZero treats a blank number field as 0.
function orZero n
  if n is empty then
    return 0
  end if
  return n
end orZero

-- plural writes "1 day" or "3 days".
function plural n, word
  if n is 1 then
    return n & " " & word
  end if
  return n & " " & word & "s"
end plural

-- daysLeft is the number of days until a loan is due back: negative once it
-- is overdue.
function daysLeft loan: record
  return date.daysBetween(the date, loan.dueDate)
end daysLeft

function isOverdue loan: record
  if loan.status is not "out" or loan.dueDate is empty then
    return false
  end if
  return daysLeft(loan) < 0
end isOverdue

-- dueLabel says, in words, where a loan stands.
function dueLabel loan: record
  if loan.dueDate is empty then
    return "No due date yet"
  end if
  if loan.status is "returned" then
    if loan.returnedOn is empty then
      return "Returned"
    end if
    set late to date.daysBetween(loan.dueDate, loan.returnedOn)
    set back to "Returned " & date.format(loan.returnedOn, "ddd D MMM YYYY")
    if late > 0 then
      return back & ", " & plural(late, "day") & " late"
    end if
    return back & ", on time"
  end if
  set left to daysLeft(loan)
  set due to date.format(loan.dueDate, "dddd D MMMM")
  if left < 0 then
    return "OVERDUE by " & plural(-left, "day") & " (was due " & due & ")"
  else if left is 0 then
    return "Due back today"
  else if left is 1 then
    return "Due back tomorrow"
  end if
  return "Due back in " & left & " days, on " & due
end dueLabel

-- loanProblem returns why a loan cannot be saved, or empty if it can.
-- beforeSave on the Loan background uses it, and so does Check out, which
-- saves a new loan from an item's card.
function loanProblem loan: record
  if text.trim(loan.borrower) is empty then
    return "A loan needs a borrower"
  end if
  if not (loan.borrowerEmail contains "@") then
    return "The borrower's email address does not look right"
  end if
  if loan.loanedOn is empty or loan.dueDate is empty then
    return "A loan needs the date it was lent and the date it is due back"
  end if
  if loan.dueDate < loan.loanedOn then
    return "The due date cannot be before the day the item was lent"
  end if
  if loan.status is "returned" and loan.returnedOn is empty then
    return "A returned loan needs the date it came back"
  end if
  if loan.status is "returned" and loan.returnCondition is empty then
    return "Record the condition the item came back in"
  end if
  if loan.status is "out" and loan.returnedOn is not empty then
    return "This loan has a return date, so mark it returned"
  end if
  if orZero(loan.extensions) > 2 then
    return "A loan can be extended at most twice"
  end if
  return empty
end loanProblem

-- sendReminder emails a borrower about a loan that is due or overdue and
-- counts the reminder on the loan. It returns false if the email failed.
-- Without an email: section in elmsley.yaml the email is logged, not sent.
function sendReminder loan: record
  set left to daysLeft(loan)
  if left < 0 then
    set subject to "Overdue: please return " & loan.itemName
    set when to "was due back on " & date.format(loan.dueDate, "dddd D MMMM")
      & ", " & plural(-left, "day") & " ago"
  else
    set subject to "Reminder: " & loan.itemName & " is due back soon"
    set when to "is due back on " & date.format(loan.dueDate, "dddd D MMMM")
  end if
  try
    email.send(
      to: loan.borrower & " <" & loan.borrowerEmail & ">",
      subject: subject,
      body: "Hi " & text.split(loan.borrower, " ")[0] & ",\n\n"
      & "The " & loan.itemName & " (" & loan.itemTag & ") you borrowed from the loan desk "
      & when & ".\n\n"
      & "Please bring it back to the desk, or reply if you need it for longer "
      & "and we will see whether it can be extended.\n\nThanks,\nThe loan desk",
    )
  catch err
    notify "Could not email " & loan.borrower & ": " & err.message
    return false
  end try
  set loan.reminders to orZero(loan.reminders) + 1
  set loan.lastReminder to the date
  save loan
  return true
end sendReminder
